# sourced by fa-*.sh. Sets T (temp dir), HOME (inside T), PATH, helpers. Call fa_init first.
fa_init() {
  T=$(mktemp -d /tmp/fa.XXXXXX); case "$T" in /tmp/fa.??????) ;; *) echo bad tmp; exit 9;; esac
  export HOME="$T/home"; mkdir -p "$HOME" "$T/bin"
  for v in $(env | grep -o '^ENVPIN_[A-Z_]*'); do unset $v; done
  cp /tmp/fa-envpin "$T/bin/ep"; chmod +x "$T/bin/ep"; export PATH="$T/bin:$PATH"
  PIDS=""
  trap fa_cleanup EXIT
}
fa_cleanup() { for p in $PIDS; do kill "$p" 2>/dev/null; done; sleep 1; case "$T" in /tmp/fa.??????) rm -rf "$T";; esac; }
fa_port() { echo $((20000 + RANDOM % 15000)); }
# fa_start_server <extra args...> : starts server in background, sets PORT, adds to PIDS, configures client+login
fa_start_server() {
  PORT=$(fa_port)
  ep server --port $PORT "$@" > "$T/s.out" 2>&1 & SP=$!; PIDS="$PIDS $SP"
  for i in $(seq 1 40); do sleep 0.25; curl -s -o /dev/null http://127.0.0.1:$PORT/api/v1/version && break; done
  TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt")
  printf '127.0.0.1\n%s\n' $PORT | ep configure >/dev/null 2>&1
  ENVPIN_TOKEN=$TOK ep login >/dev/null 2>&1
}
