// Keep x264's version-specific structures on the C side of the ABI.
#include <stdint.h>
#include <stdlib.h>
#include <libyuv/convert.h>
#include <x264.h>

typedef struct {
    x264_t *codec;
    x264_picture_t picture;
    int width, height;
    int moving;
    int64_t pts;
} desk_encoder;

enum { STILL_CRF = 15, MOTION_CRF = 22 };

desk_encoder *desk_encoder_open(int width, int height, int fps, int kbps, int threads) {
    x264_param_t p;
    if (x264_param_default_preset(&p, "superfast", "zerolatency") < 0) return NULL;
    p.i_width = width;
    p.i_height = height;
    p.i_csp = X264_CSP_I420;
    p.i_fps_num = fps;
    p.i_fps_den = 1;
    p.i_timebase_num = 1;
    p.i_timebase_den = fps;
    p.i_threads = threads;
    p.b_sliced_threads = 1;
    p.i_bframe = 0;
    p.b_repeat_headers = 1;
    p.b_annexb = 1;
    // Window switches should not trigger full-screen IDRs. Decoders can
    // request recovery immediately; the periodic safety refresh stays.
    p.i_scenecut_threshold = 0;
    p.i_keyint_max = X264_KEYINT_MAX_INFINITE;
    p.rc.i_rc_method = X264_RC_CRF;
    // Avoid variance-based AQ taking bits from high-contrast text.
    p.rc.i_aq_mode = X264_AQ_NONE;
    p.rc.f_rf_constant = STILL_CRF;
    p.rc.i_vbv_max_bitrate = kbps;
    p.rc.i_vbv_buffer_size = kbps * 3 / 20; // 150 ms of burst capacity
    p.i_log_level = X264_LOG_ERROR;
    if (x264_param_apply_profile(&p, "baseline") < 0) return NULL;

    desk_encoder *enc = calloc(1, sizeof(*enc));
    if (!enc) return NULL;
    enc->codec = x264_encoder_open(&p);
    if (!enc->codec || x264_picture_alloc(&enc->picture, p.i_csp, width, height) < 0) {
        if (enc->codec) x264_encoder_close(enc->codec);
        free(enc);
        return NULL;
    }
    enc->width = width;
    enc->height = height;
    return enc;
}

int desk_encoder_frame(desk_encoder *enc, const uint8_t *bgrx, int idr, int moving, const uint8_t **out) {
    x264_image_t *im = &enc->picture.img;
    // libyuv calls the little-endian B,G,R,X byte order ARGB.
    // A repeat keeps the previous I420 input, but x264 still produces a
    // fresh predictive picture and advances its reference chain.
    if (!bgrx && (enc->pts == 0 || idr)) return -1;
    // Change CRF only at a transition. Keep VBV active for every picture,
    // including the cached pictures that refine a newly static desktop.
    if (enc->moving != moving) {
        x264_param_t p;
        x264_encoder_parameters(enc->codec, &p);
        p.rc.f_rf_constant = moving ? MOTION_CRF : STILL_CRF;
        if (x264_encoder_reconfig(enc->codec, &p) < 0) return -1;
        enc->moving = moving;
    }
    if (bgrx && ARGBToI420(bgrx, enc->width * 4,
                   im->plane[0], im->i_stride[0],
                   im->plane[1], im->i_stride[1],
                   im->plane[2], im->i_stride[2], enc->width, enc->height)) return -1;
    enc->picture.i_pts = enc->pts++;
    enc->picture.i_type = idr ? X264_TYPE_IDR : X264_TYPE_AUTO;
    x264_nal_t *nals = NULL;
    x264_picture_t result;
    int count = 0;
    int bytes = x264_encoder_encode(enc->codec, &nals, &count, &enc->picture, &result);
    if (bytes <= 0 || count <= 0 || !nals) return -1;
    // x264 guarantees all NAL payloads for one picture are contiguous.
    *out = nals[0].p_payload;
    return bytes;
}

void desk_encoder_close(desk_encoder *enc) {
    x264_picture_clean(&enc->picture);
    x264_encoder_close(enc->codec);
    free(enc);
}
