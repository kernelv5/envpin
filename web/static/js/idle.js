// Client-side auto-lock timer. Activity only records a timestamp; a single timer re-checks
// against it, so a sleeping laptop or throttled background tab still locks as soon as the
// page runs again.

/**
 * createIdleTimer({timeoutMs, onExpire, now, setTimer, clearTimer}) ->
 *   {start(), stop(), reset(), setTimeoutMs(ms), getTimeoutMs(), check()}
 * `now`, `setTimer` and `clearTimer` are injectable for tests.
 */
export function createIdleTimer(opts) {
  const now = opts.now || (() => Date.now());
  const setTimer = opts.setTimer || ((fn, ms) => setTimeout(fn, ms));
  const clearTimer = opts.clearTimer || ((id) => clearTimeout(id));
  let timeoutMs = opts.timeoutMs;
  let last = now();
  let timer = null;
  let running = false;

  function schedule(ms) {
    if (timer !== null) clearTimer(timer);
    timer = setTimer(check, Math.max(ms, 250));
  }

  function check() {
    timer = null;
    if (!running) return;
    const idle = now() - last;
    if (idle >= timeoutMs) {
      running = false;
      opts.onExpire();
    } else {
      schedule(timeoutMs - idle);
    }
  }

  return {
    start() {
      running = true;
      last = now();
      schedule(timeoutMs);
    },
    stop() {
      running = false;
      if (timer !== null) clearTimer(timer);
      timer = null;
    },
    reset() {
      if (running) last = now();
    },
    setTimeoutMs(ms) {
      timeoutMs = ms;
      if (running) {
        last = now();
        schedule(timeoutMs);
      }
    },
    getTimeoutMs: () => timeoutMs,
    check,
  };
}

/**
 * Keepalive rule: send one only if the person was active since the last request, and the last
 * request is at least min(maxMs, timeoutMs/3) old. So at most one per maxMs, and more often
 * when the configured timeout is short, but never while idle.
 */
export function shouldKeepalive({ now, lastActivity, lastRequest, timeoutMs, maxMs = 60000 }) {
  if (lastActivity <= lastRequest) return false;
  return now - lastRequest >= Math.min(maxMs, timeoutMs / 3);
}
