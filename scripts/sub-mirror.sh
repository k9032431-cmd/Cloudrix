#!/usr/bin/env bash
# Subscription mirror: run on a separate small server whose domain is not
# blocked. It takes subscription requests on that domain and passes them to
# the Cloudrix panel, with the device ID and the user's real IP, so users can
# update their subscription even when the panel domain is blocked.
#
#   bash <(curl -fsSL https://raw.githubusercontent.com/k9032431-cmd/Cloudrix/main/scripts/sub-mirror.sh)
#
# Without questions:
#   MIRROR_DOMAIN=sub.example.com PANEL_URL=https://panel.example.com:2053 \
#   MIRROR_SECRET=... bash sub-mirror.sh
#
# Needs: Debian/Ubuntu or Alma/Rocky, root, ports 80 and 443 free, and the
# mirror domain's A record pointing at this server.
set -euo pipefail

die() { echo "ERROR: $*" >&2; exit 1; }
[[ $(id -u) == 0 ]] || die "run as root"

ask() { # ask VAR "question" [secret]
  local var=$1 q=$2 v=${!1-}
  while [[ -z $v ]]; do
    if [[ ${3-} == secret ]]; then read -rsp "$q: " v </dev/tty; echo; else read -rp "$q: " v </dev/tty; fi
  done
  printf -v "$var" '%s' "$v"
}

ask MIRROR_DOMAIN "Mirror domain (new, not blocked), e.g. sub.example.com"
ask PANEL_URL "Panel address, e.g. https://panel.example.com:2053"
ask MIRROR_SECRET "Mirror secret (Panel: Settings -> Subscription branding)" secret

MIRROR_DOMAIN=${MIRROR_DOMAIN#http*://}; MIRROR_DOMAIN=${MIRROR_DOMAIN%%/*}
PANEL_URL=${PANEL_URL%/}
[[ $MIRROR_DOMAIN =~ ^[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ ]] || die "bad mirror domain: $MIRROR_DOMAIN"
[[ $PANEL_URL =~ ^https?://[^/[:space:]]+$ ]] || die "panel address must look like https://panel.example.com:2053"
[[ $MIRROR_SECRET =~ ^[A-Za-z0-9_-]+$ ]] || die "the secret has unexpected characters: copy it again from the panel"

if ! command -v caddy >/dev/null; then
  echo "Installing Caddy..."
  if command -v apt-get >/dev/null; then
    apt-get update -qq
    apt-get install -y -qq debian-keyring debian-archive-keyring apt-transport-https curl gnupg >/dev/null
    curl -fsSL https://dl.cloudsmith.io/public/caddy/stable/gpg.key | gpg --batch --yes --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
    curl -fsSL https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt >/etc/apt/sources.list.d/caddy-stable.list
    apt-get update -qq && apt-get install -y -qq caddy >/dev/null
  elif command -v dnf >/dev/null; then
    dnf install -y -q 'dnf-command(copr)' && dnf copr enable -y @caddy/caddy && dnf install -y -q caddy
  else
    die "unsupported system: install Caddy by hand (caddyserver.com) and run again"
  fi
fi

# the mirror passes every request on to the panel: the subscription, its page
# and the page's files; the secret header tells the panel the request came
# through the mirror and that X-Cloudrix-Client-Ip is the user's real IP
install -d -m 755 /etc/caddy
cat >/etc/caddy/Caddyfile <<EOF
# Cloudrix subscription mirror (made by sub-mirror.sh)
$MIRROR_DOMAIN {
	encode gzip
	reverse_proxy $PANEL_URL {
		header_up Host {upstream_hostport}
		header_up X-Cloudrix-Mirror "$MIRROR_SECRET"
		header_up X-Cloudrix-Client-Ip {remote_host}
	}
}
EOF
chown root:caddy /etc/caddy/Caddyfile 2>/dev/null || true
chmod 640 /etc/caddy/Caddyfile

caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null || die "Caddy refused the config"
systemctl enable caddy >/dev/null 2>&1
systemctl restart caddy

echo
echo "Done. Mirror: https://$MIRROR_DOMAIN -> $PANEL_URL"
echo "Caddy gets the HTTPS certificate by itself in a minute (ports 80 and 443 must be open)."
echo "Now in the panel: Settings -> Subscription branding -> Subscription mirror URL = https://$MIRROR_DOMAIN"
echo "Logs: journalctl -u caddy -f"
