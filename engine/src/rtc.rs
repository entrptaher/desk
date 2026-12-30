// Send H.264 directly from our encoder. Only the handshake uses the gateway.
use std::{
    sync::{Arc, atomic::Ordering},
    time::{Duration, Instant},
};

use anyhow::{Context, Result, bail, ensure};
use axum::extract::ws::{Message, WebSocket};
use bytes::Bytes;
use serde::Deserialize;
use tokio::{
    sync::{Mutex, Notify},
    time::timeout,
};
use webrtc::{
    api::{
        APIBuilder,
        interceptor_registry::register_default_interceptors,
        media_engine::{MIME_TYPE_H264, MediaEngine},
    },
    ice_transport::ice_server::RTCIceServer,
    interceptor::registry::Registry,
    peer_connection::{
        RTCPeerConnection,
        configuration::RTCConfiguration,
        peer_connection_state::RTCPeerConnectionState,
        sdp::{sdp_type::RTCSdpType, session_description::RTCSessionDescription},
    },
    rtcp::payload_feedbacks::{
        full_intra_request::FullIntraRequest, picture_loss_indication::PictureLossIndication,
    },
    rtp::{
        codecs::h264::H264Payloader,
        packet::Packet,
        packetizer::{Packetizer, new_packetizer},
        sequence::new_random_sequencer,
    },
    rtp_transceiver::rtp_codec::{RTCRtpCodecCapability, RTCRtpCodecParameters, RTPCodecType},
    track::track_local::{TrackLocalWriter, track_local_static_rtp::TrackLocalStaticRTP},
};

use super::{Controls, INPUT_LIMIT, Options, stream};

#[derive(Deserialize)]
struct Offer {
    offer: RTCSessionDescription,
}

pub(super) async fn session(ws: &mut WebSocket, options: &Options) -> Result<()> {
    let mut media = MediaEngine::default();
    let codec = RTCRtpCodecCapability {
        mime_type: MIME_TYPE_H264.into(),
        clock_rate: 90_000,
        sdp_fmtp_line: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"
            .into(),
        ..Default::default()
    };
    media.register_codec(
        RTCRtpCodecParameters {
            capability: codec.clone(),
            payload_type: 125,
            ..Default::default()
        },
        RTPCodecType::Video,
    )?;
    let interceptors = register_default_interceptors(Registry::new(), &mut media)?;
    let api = APIBuilder::new()
        .with_media_engine(media)
        .with_interceptor_registry(interceptors)
        .build();
    let pc = api
        .new_peer_connection(RTCConfiguration {
            ice_servers: vec![RTCIceServer {
                urls: vec!["stun:stun.l.google.com:19302".into()],
                ..Default::default()
            }],
            ..Default::default()
        })
        .await?;
    let peer = Peer {
        pc,
        track: Arc::new(TrackLocalStaticRTP::new(
            codec,
            "video".into(),
            "desktop".into(),
        )),
        packets: Mutex::new(Packets::new()),
    };
    let result = stream(ws, options, Some(&peer)).await;
    peer.pc.close().await?;
    result
}

pub(super) struct Peer {
    pc: RTCPeerConnection,
    track: Arc<TrackLocalStaticRTP>,
    packets: Mutex<Packets>,
}

impl Peer {
    pub(super) async fn connect(
        &self,
        ws: &mut WebSocket,
        controls: &Arc<Controls>,
        ended: &Arc<Notify>,
    ) -> Result<()> {
        let Some(Ok(Message::Text(raw))) = timeout(Duration::from_secs(8), ws.recv()).await? else {
            bail!("missing offer")
        };
        let Offer { offer } = serde_json::from_str(&raw)?;
        ensure!(offer.sdp_type == RTCSdpType::Offer, "expected offer");

        let ready = Arc::new(Notify::new());
        self.on_input(controls, ended, &ready);
        let failed = ended.clone();
        self.pc
            .on_peer_connection_state_change(Box::new(move |state| {
                if matches!(
                    state,
                    RTCPeerConnectionState::Failed
                        | RTCPeerConnectionState::Disconnected
                        | RTCPeerConnectionState::Closed
                ) {
                    failed.notify_one();
                }
                Box::pin(async {})
            }));
        let sender = self.pc.add_track(self.track.clone()).await?;
        self.pc.set_remote_description(offer).await?;
        let answer = self.pc.create_answer(None).await?;
        let mut gathered = self.pc.gathering_complete_promise().await;
        self.pc.set_local_description(answer).await?;
        // Use host candidates even if the STUN server is unreachable.
        tokio::select! {
            _ = timeout(Duration::from_millis(2500), gathered.recv()) => (),
            _ = ws.recv() => bail!("signaling interrupted"),
        }
        let answer = self
            .pc
            .local_description()
            .await
            .context("missing SDP answer")?;
        ws.send(Message::text(
            serde_json::json!({"answer": answer}).to_string(),
        ))
        .await?;

        // The ordered input channel opens after ICE and DTLS. Never capture for
        // a half-open session. A failed viewer can close signaling and retry.
        tokio::select! {
            result=timeout(Duration::from_secs(10), ready.notified())=> result?,
            _=ended.notified()=>bail!("connection failed"),
            _=ws.recv()=>bail!("signaling interrupted"),
        }
        let keyframe = controls.keyframe.clone();
        tokio::spawn(async move {
            // RTCP also drives webrtc-rs's NACK interceptor. Closing the peer
            // stops the sender and ends this read loop.
            while let Ok((packets, _)) = sender.read_rtcp().await {
                if packets.iter().any(|p| {
                    p.as_any().is::<PictureLossIndication>() || p.as_any().is::<FullIntraRequest>()
                }) {
                    keyframe.store(true, Ordering::Relaxed);
                }
            }
        });
        Ok(())
    }

    fn on_input(&self, controls: &Arc<Controls>, ended: &Arc<Notify>, ready: &Arc<Notify>) {
        // Keep only a weak reference. Closing signaling must release pressed
        // keys even if the remote browser never closes its data channel.
        let controls = Arc::downgrade(controls);
        let ready = ready.clone();
        let ended = ended.clone();
        self.pc.on_data_channel(Box::new(move |channel| {
            if channel.label() != "input"
                || !channel.ordered()
                || channel.max_packet_lifetime().is_some()
                || channel.max_retransmits().is_some()
            {
                ended.notify_one();
                return Box::pin(async {});
            }
            let open = ready.clone();
            let close = ended.clone();
            let failed = ended.clone();
            let input = controls.clone();
            channel.on_open(Box::new(move || {
                open.notify_one();
                Box::pin(async {})
            }));
            channel.on_close(Box::new(move || {
                close.notify_one();
                Box::pin(async {})
            }));
            channel.on_message(Box::new(move |msg| {
                let input = input.clone();
                let failed = failed.clone();
                Box::pin(async move {
                    let Some(controls) = input.upgrade() else {
                        return;
                    };
                    if msg.is_string
                        && msg.data.len() <= INPUT_LIMIT
                        && let Ok(text) = std::str::from_utf8(&msg.data)
                        && controls.send(text).await.is_ok()
                    {
                        return;
                    }
                    failed.notify_one();
                })
            }));
            Box::pin(async {})
        }));
    }

    pub(super) async fn write(&self, data: &Bytes) -> Result<()> {
        let packets = self.packets.lock().await.frame(data, Instant::now())?;
        for packet in packets {
            self.track.write_rtp(&packet).await?;
        }
        Ok(())
    }
}

// Damage-driven capture can pause for seconds between updates. Advance the
// 90 kHz RTP clock before packetizing the current picture, not the next one.
struct Packets {
    packetizer: Box<dyn Packetizer + Send + Sync>,
    last: Instant,
}
impl Packets {
    fn new() -> Self {
        Self {
            packetizer: Box::new(new_packetizer(
                1160,
                125,
                0,
                Box::new(H264Payloader::default()),
                Box::new(new_random_sequencer()),
                90_000,
            )),
            last: Instant::now(),
        }
    }
    fn frame(&mut self, data: &Bytes, now: Instant) -> Result<Vec<Packet>> {
        let ticks = (now.duration_since(self.last).as_secs_f64() * 90000.).round() as u32;
        self.last = now;
        self.packetizer.skip_samples(ticks.max(1));
        Ok(self.packetizer.packetize(data, 0)?)
    }
}

#[test]
fn rtp_fragments_keep_one_timestamp_and_idle_gap() {
    let mut packets = Packets::new();
    let mut nal = vec![0, 0, 0, 1, 0x65];
    nal.extend([7; 3000]);
    let data = Bytes::from(nal);
    let start = Instant::now();
    let frame = packets.frame(&data, start).unwrap();
    assert!(frame.len() > 1);
    for (i, p) in frame.iter().enumerate() {
        assert_eq!(p.header.timestamp, frame[0].header.timestamp);
        assert_eq!(p.header.marker, i + 1 == frame.len());
        assert!(p.payload.len() <= 1148);
    }
    let next = packets
        .frame(&data, start + Duration::from_secs(2))
        .unwrap();
    assert_eq!(
        next[0]
            .header
            .timestamp
            .wrapping_sub(frame[0].header.timestamp),
        180000
    );
    assert_eq!(
        next[0].header.sequence_number,
        frame.last().unwrap().header.sequence_number.wrapping_add(1)
    );
}
