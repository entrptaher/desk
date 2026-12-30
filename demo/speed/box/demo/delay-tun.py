"""Hold every packet the kernel routes into a tun device, then send it out on an
ethernet interface unchanged. The sandbox kernel has no netem, so this is how a
real delay gets added to the link.

Usage: delay-tun.py TUN ETH GATEWAY_MAC DELAY_MS
"""
import fcntl
import os
import socket
import struct
import sys
import threading
import time
from collections import deque

tun_name, eth, gateway_mac, delay_ms = sys.argv[1:5]
delay = float(delay_ms) / 1000.0
TUNSETIFF = 0x400454CA
IFF_TUN, IFF_NO_PI = 0x0001, 0x1000

tun = os.open('/dev/net/tun', os.O_RDWR)
fcntl.ioctl(tun, TUNSETIFF, struct.pack('16sH', tun_name.encode(), IFF_TUN | IFF_NO_PI))

src_mac = open('/sys/class/net/%s/address' % eth).read().strip()
header = (bytes.fromhex(gateway_mac.replace(':', ''))
          + bytes.fromhex(src_mac.replace(':', ''))
          + b'\x08\x00')

out = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(0x0800))
out.bind((eth, 0))

queue = deque()
cond = threading.Condition()
sent = 0


def reader():
    while True:
        packet = os.read(tun, 65536)
        with cond:
            queue.append((time.monotonic() + delay, packet))
            cond.notify()


def writer():
    global sent
    while True:
        with cond:
            while not queue:
                cond.wait()
            due, packet = queue[0]
            wait = due - time.monotonic()
            if wait > 0:
                cond.wait(wait)
                continue
            queue.popleft()
        out.send(header + packet)
        sent += 1
        if sent % 200 == 0:
            print('forwarded %d packets' % sent, flush=True)


print('delaying %s -> %s by %d ms' % (tun_name, eth, int(delay_ms)), flush=True)
threading.Thread(target=reader, daemon=True).start()
writer()
