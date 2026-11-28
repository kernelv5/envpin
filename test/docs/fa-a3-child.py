import signal, sys, time
cnt = {}
def h(s, f): cnt[s] = cnt.get(s, 0) + 1
for s in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP, signal.SIGQUIT): signal.signal(s, h)
print('ready', flush=True)
end = time.time() + 3
while time.time() < end: time.sleep(0.05)
print('COUNTS', {signal.Signals(k).name: v for k, v in cnt.items()}, flush=True)
sys.exit(50)
