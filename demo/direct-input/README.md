# Desk and Selkies: input latency, 1080p over direct WebRTC

The source of the tested final build is in commit 32bee09. Both used two 2-vCPU, 4 GiB machines with a 109 ms round trip.

| Maximum delay | Desk | Selkies |
|---|---:|---:|
| File manager | 185.5 ms | 191.9 ms |
| Keys with pointer movement | 170.5 ms | 173.8 ms |
| Keys during motion | 174.0 ms | 266.0 ms |

These results do not prove that Desk always beats Selkies on worst-case latency. The first two differences are small. The third one comes mostly from one Selkies spike in a session with packet loss. In its second session, the Selkies maximum was 168.6 ms.

Desk used about half of the host memory. Selkies showed more frames per second and showed static icons more accurately. The first test build had an incomplete sequence. See [incident.md](incident.md).

- [Method and limits](Notes.md)
- [Results](Results.csv) and [per session](Summary.csv)
- [Raw test data](Evidence.zip)
- [Final build and source](Desk-extended-linux-amd64.tar.gz)
- [First test build and source](Desk-linux-amd64.tar.gz)
- [Chart](comparison.html)
