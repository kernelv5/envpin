#!/usr/bin/env bash
# B: TLS cookie Secure + HSTS; allowed_cidrs before auth (peer = this host's non-loopback address)
. "$(dirname "$0")/fa-lib.sh"; fa_init
IP=$(hostname -I | awk '{print $1}'); echo "non-loopback addr: ${IP%.*}.x"
P=$(fa_port)
ep server --address 0.0.0.0 --tls --port $P --allowed-cidrs 203.0.113.0/24 > "$T/s.out" 2>&1 & PIDS="$!"; sleep 3
TOK=$(sed -n 's/^admin_token=//p' "$HOME/.envpin/data/admin-token.txt"); PW=$(sed -n 's/^web_password=//p' "$HOME/.envpin/data/admin-token.txt")
echo "--- from non-loopback peer, outside CIDR, NO token:"
curl -sk -o "$T/r" -w "%{http_code}\n" https://$IP:$P/api/v1/health; cat "$T/r"; echo
echo "--- outside CIDR, WRONG token (does it count/auth? expect 403 not 401)"
curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer epk_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" https://$IP:$P/api/v1/ping
echo "--- outside CIDR, VALID token"
curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $TOK" https://$IP:$P/api/v1/ping
echo "--- loopback peer is always allowed"
curl -sk -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer $TOK" https://127.0.0.1:$P/api/v1/ping
echo "--- HSTS + Secure cookie over HTTPS"
curl -sk -D - -o /dev/null -X POST -H 'Content-Type: application/json' -d "{\"username\":\"admin\",\"password\":\"$PW\"}" https://127.0.0.1:$P/api/v1/auth/login | tr -d '\r' | grep -i "strict-transport\|set-cookie\|HTTP/" | sed 's/=[A-Za-z0-9_-]\{20,\};/=<sid>;/'
echo "--- 403 response from CIDR carries security headers?"
curl -sk -D - -o /dev/null https://$IP:$P/api/v1/health | tr -d '\r' | grep -i "content-security\|strict" | cut -c1-60
echo "--- X-Forwarded-For ignored (loopback peer w/ XFF from outside)"
curl -sk -o /dev/null -w "%{http_code}\n" -H "X-Forwarded-For: 203.0.113.9" -H "Authorization: Bearer $TOK" https://127.0.0.1:$P/api/v1/ping
echo "--- other server in cidr containing own IP: allowed"
