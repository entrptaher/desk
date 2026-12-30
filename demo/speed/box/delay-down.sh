#!/bin/bash
# Take the delay from delay-up.sh away again.
set -uo pipefail
pkill -f delay-tun.py || true
while sudo iptables -t mangle -D OUTPUT -p udp -j MARK --set-mark 1 2>/dev/null; do :; done
while sudo iptables -t mangle -D OUTPUT -p udp -d 172.16.0.0/30 -j RETURN 2>/dev/null; do :; done
sudo ip rule del fwmark 1 table 100 2>/dev/null || true
sudo ip route flush table 100 2>/dev/null || true
sudo ip tuntap del dev tun0 mode tun 2>/dev/null || true
echo "delay removed"
