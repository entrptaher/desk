#!/bin/bash
# Add a real delay to every UDP packet this box sends (the desktop link), except
# to its own subnet. The kernel has no netem, so the packets are marked, routed
# into a tun device and held there by delay-tun.py before they go out on eth0.
# Usage: delay-up.sh [DELAY_MS]
set -euo pipefail
delay=${1:-300}
addr=$(ip -4 -o addr show dev eth0 | awk '{print $4}' | cut -d/ -f1)
mac=$(ip neigh show dev eth0 | awk '{print $3; exit}')
mtu=$(cat /sys/class/net/eth0/mtu)

bash /data/home/delay-down.sh >/dev/null 2>&1 || true

sudo ip tuntap add dev tun0 mode tun
sudo ip addr add "$addr/32" dev tun0
sudo ip link set tun0 mtu "$mtu" up
sudo ip rule add fwmark 1 table 100
sudo ip route add default dev tun0 src "$addr" table 100
sudo iptables -t mangle -A OUTPUT -p udp -d 172.16.0.0/30 -j RETURN
sudo iptables -t mangle -A OUTPUT -p udp -j MARK --set-mark 1

sudo setsid python3 /data/home/demo/delay-tun.py tun0 eth0 "$mac" "$delay" \
  >/tmp/delay.log 2>&1 </dev/null &
sleep 1
echo "delay $delay ms on all udp except 172.16.0.0/30 (gateway $mac)"
cat /tmp/delay.log
