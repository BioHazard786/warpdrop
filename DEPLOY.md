# Deploying WarpDrop

One container does everything: the web app, signaling, the encrypted relay and `/api/config`. You bring a reverse proxy (Caddy or Nginx) for HTTPS.

## The stack

| Service | Bound to | What it is |
|---|---|---|
| `warpdrop` | `127.0.0.1:8080` | The app: web UI, `/ws`, `/relay/`, `/api/config`, `/healthz`, and the CLI installer at `/install.sh` (`curl -fsSL https://your.domain/install.sh \| bash`) |
| `coturn` | host network | **Optional** TURN server, only with `--profile turn` |

Nothing binds a public port: a same-host proxy is the only way in.

## Prerequisites

1. A server with Docker and Docker Compose.
2. A domain pointing at it (browsers need HTTPS for WebRTC and the download service worker).
3. Caddy or Nginx on the host, serving 443.

## 1. Run it

```bash
mkdir warpdrop && cd warpdrop
curl -fsSL https://raw.githubusercontent.com/BioHazard786/warpdrop/main/docker-compose.yml -o docker-compose.yml
curl -fsSL https://raw.githubusercontent.com/BioHazard786/warpdrop/main/.env.example -o .env   # optional: every setting has a working default
docker compose up -d
curl -s http://127.0.0.1:8080/healthz        # ok
curl -s http://127.0.0.1:8080/api/config     # {"v":2,"iceServers":[...],"relay":true,...}
```

To pin a release instead of `latest`, set `WARPDROP_VERSION=2.3.0` in `.env`.

To run your own changes, clone the repository and build the image under a local tag: `docker build -t ghcr.io/biohazard786/warpdrop:dev . && WARPDROP_VERSION=dev docker compose up -d`.

## 2. Hook up your proxy

### Caddy

[`deploy/Caddyfile.sample`](deploy/Caddyfile.sample): already uses `drop.warplabs.info` (change it if you host elsewhere), then reload Caddy. It gets certificates itself and handles the WebSocket upgrades on `/ws` and `/relay/` without extra settings.

### Nginx

[`deploy/nginx.conf.sample`](deploy/nginx.conf.sample): domains are `drop.warplabs.info` (change it if you host elsewhere), add your certificate paths (certbot works), then `nginx -t && systemctl reload nginx`. Two parts matter and must stay:

- `/ws` and `/relay/` need the `Upgrade`/`Connection` headers, or signaling and the relay silently break.
- `proxy_buffering off` on those locations, so relayed file data streams instead of piling up in Nginx.

### Anything else

Proxy everything on your domain to `127.0.0.1:8080` with WebSocket upgrade support, set `Host` and `X-Forwarded-For`, and give relay connections a long read timeout (an hour is fine).

Both samples were validated with `caddy validate` / `nginx -t`, and a transfer through the Nginx sample over TLS was byte-verified.

## 3. Settings

All optional. Set them in `.env` (compose passes them to the container).

| Variable | Default | What it does |
|---|---|---|
| `RELAY` | `on` | The encrypted WebSocket relay used when direct WebRTC fails. `off` disables it. |
| `RELAY_MAX_MBPS` | `0` | Per-connection relay speed cap in megabits per second. `0` = unlimited. |
| `RELAY_MAX_CONNS` | `200` | Simultaneous relayed transfers (each is two sockets). |
| `ALLOWED_ORIGINS` | empty | Extra browser origins allowed to open `/ws`, comma separated. The site's own host is always allowed. The CLI sends no origin and is always allowed. |
| `TRUSTED_PROXIES` | `127.0.0.1,172.16.0.0/12` | Peers whose `X-Forwarded-For` is trusted, so rate limits see the real client IP. The default covers a host proxy reaching the container through Docker's bridge. **Set this to your proxy's address if it isn't on this host.** |
| `RATE_LIMIT_SCALE` | `1` | Multiplies the per-IP limits (below). Raise it when many people share one address. |
| `ANDROID_CERT_SHA256`, `ANDROID_PACKAGE` | empty, `com.biohazard786.warpdrop` | Only if you publish your own build of the Android app: its signing-certificate SHA-256 fingerprint(s), comma separated. The server then serves `/.well-known/assetlinks.json` so your share links open the app instead of the browser. |
| `NEARBY_V4_URL`, `NEARBY_V6_URL` | empty | IPv4-only and IPv6-only addresses of this server (for example `https://v4.drop.example.com`), so dual-stack devices are listed on both of their networks. See "Nearby on dual-stack networks" below. |
| `VPN_ASN_DB` | the iptoasn.com dataset | Where the server loads the IP-to-network table it uses to tell users "you seem to be on a VPN": a URL or a file path (`ip2asn-combined.tsv(.gz)`), reloaded daily, kept in memory (about 3 MB). `off` disables the hint. Clients' addresses are looked up locally, never sent anywhere. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `LOG_FORMAT` | `json` | `json` for production, `text` for plain key=value lines, `color` for tinted local output (no colors when not a terminal). |
| `STUN_URLS` | Google STUN | STUN servers, comma separated. |
| `TURN_URLS`, `TURN_SECRET` | empty | TURN is offered to clients only when **both** are set. |

### Rate limits

Per client IP: **10 new rooms per minute (burst 5)**, 30 joins per minute (burst 10), 30 relay requests per minute (burst 10), and 20 simultaneous connections. They exist so room numbers can't be guessed or the server flooded. If an office, school or carrier-grade NAT puts hundreds of users behind one address, they share these limits: set `RATE_LIMIT_SCALE=5` (or more).

Behind a proxy, rate limiting is only per real user if `TRUSTED_PROXIES` is correct. If it is wrong, everyone appears to come from the proxy's address and shares one limit.

**The Nearby list depends on this too.** It groups browsers and apps by public IP, and treats private addresses as one shared "home network". If `TRUSTED_PROXIES` doesn't match your proxy, every visitor looks like the proxy's private address and **strangers will see each other in the Nearby list** (up to 50 per list). Check it after deploying: open the site from two networks (for example Wi-Fi and a phone on mobile data) and confirm they do not list each other. Nearby sockets use `/ws?lobby=1`, the same path as signaling, so no proxy change is needed.

**Behind Cloudflare's proxy (orange cloud).** Cloudflare puts its own edge address in front of your proxy, so the logs show `104.x` / `172.64-71.x` addresses and Nearby sees nobody on your Wi-Fi. Add Cloudflare's ranges to `TRUSTED_PROXIES` (keep the defaults), so the server walks past them to the real client in `X-Forwarded-For`:

```bash
# .env, then `docker compose up -d`. The current list is at https://www.cloudflare.com/ips-v4 and /ips-v6
TRUSTED_PROXIES=127.0.0.1,172.16.0.0/12,173.245.48.0/20,103.21.244.0/22,103.22.200.0/22,103.31.4.0/22,141.101.64.0/18,108.162.192.0/18,190.93.240.0/20,188.114.96.0/20,197.234.240.0/22,198.41.128.0/17,162.158.0.0/15,104.16.0.0/13,104.24.0.0/14,172.64.0.0/13,131.0.72.0/22,2400:cb00::/32,2606:4700::/32,2803:f800::/32,2405:b500::/32,2405:8100::/32,2a06:98c0::/29,2c0f:f248::/32
```

Your host proxy must keep the incoming `X-Forwarded-For` and append to it: nginx's `$proxy_add_x_forwarded_for` (see `deploy/nginx.conf.sample`) does. Caddy replaces it unless Cloudflare is trusted, so add this to the top of the Caddyfile:

```
{
	servers {
		trusted_proxies static 173.245.48.0/20 103.21.244.0/22 103.22.200.0/22 103.31.4.0/22 141.101.64.0/18 108.162.192.0/18 190.93.240.0/20 188.114.96.0/20 197.234.240.0/22 198.41.128.0/17 162.158.0.0/15 104.16.0.0/13 104.24.0.0/14 172.64.0.0/13 131.0.72.0/22 2400:cb00::/32 2606:4700::/32 2803:f800::/32 2405:b500::/32 2405:8100::/32 2a06:98c0::/29 2c0f:f248::/32
	}
}
```

Only let Cloudflare (or your proxy) reach the origin, or anyone could forge `X-Forwarded-For`. Check with `docker compose logs`: the `ip` in `nearby joined` should now be your real public address, the same for two devices on one Wi-Fi.

### Nearby on dual-stack networks

A home network usually has one public IPv4 address and an IPv6 /64, and the server lists devices by the address they connect from. A browser that prefers IPv6 and a CLI that uses IPv4 (or one device on a VPN that only tunnels one of them) then land in different lists. Give the server one hostname per address family and every client proves both of its addresses when it joins:

1. DNS: `v4.drop.example.com` with only an **A** record, `v6.drop.example.com` with only an **AAAA** record, both pointing straight at this server. Behind Cloudflare they must be **DNS only (grey cloud)**: through the proxy, Cloudflare would answer on both families and hide the client's address.
2. Proxy both names to the app like the main one. Only `/api/net` is used:
   ```
   v4.drop.example.com, v6.drop.example.com {
   	reverse_proxy /api/net 127.0.0.1:8080
   }
   ```
3. In `.env`: `NEARBY_V4_URL=https://v4.drop.example.com` and `NEARBY_V6_URL=https://v6.drop.example.com`, then `docker compose up -d`.

Check it: `curl -4 https://v4.drop.example.com/api/net` and `curl -6 https://v6.drop.example.com/api/net` each return a `token`, and `/api/config` lists both in `netUrls`. A server without IPv6 can leave `NEARBY_V6_URL` empty. Nothing else changes: without these the list works as before, by the one address each client connects from.

## 4. TURN (optional)

You usually don't need it: when a direct connection fails, WarpDrop automatically relays through the app itself, with the same end-to-end encryption. Run TURN only if you want to keep transfers peer-to-peer across strict NATs, or to take relay bandwidth off the app server.

1. Pick a secret: `openssl rand -hex 32`.
2. In `.env`:
   ```
   TURN_SECRET=<the secret>
   TURN_REALM=turn.example.com
   TURN_EXTERNAL_IP=203.0.113.10                    # the server's public IP
   TURN_URLS=turn:turn.example.com:3478?transport=udp,turn:turn.example.com:3478?transport=tcp
   ```
3. Open **3478 (TCP and UDP)** and **49160-49200 (UDP)** in your firewall, and point `turn.example.com` at the server.
4. Without a clone of the repository, fetch coturn's config first:
   ```bash
   mkdir -p deploy && curl -fsSL https://raw.githubusercontent.com/BioHazard786/warpdrop/main/deploy/turnserver.conf -o deploy/turnserver.conf
   ```
5. `docker compose --profile turn up -d`

There are no static TURN users. The app hands every client a **time-limited credential** (24 hours) derived from `TURN_SECRET`, so nothing secret ships in the web bundle.

The shipped `deploy/turnserver.conf` is hardened and was tested against a real coturn: the relay **refuses to connect to private, loopback, link-local (including cloud metadata `169.254.169.254`) and CGNAT addresses**, so a TURN credential can't be used to reach your internal network. It also caps concurrent allocations (100), allocations per user (12) and per-session speed (100 Mbit/s). Wrong or expired credentials are rejected. `docker compose --profile turn up` refuses to start without `TURN_SECRET`, `TURN_REALM` and `TURN_EXTERNAL_IP`.

TLS (`turns:` on 5349) is off by default because it needs certificates. To enable it, mount your certificate and key, remove `no-tls`/`no-dtls` from `deploy/turnserver.conf`, and add `cert=` and `pkey=` lines.

## 5. Updating

```bash
docker compose pull && docker compose up -d
```

v2 is not compatible with v1: update the server and the CLI together.

## Troubleshooting

- **Transfers connect but never move / "WebSocket disconnects immediately"**: the proxy isn't forwarding upgrade headers on `/ws` and `/relay/`.
- **`rate_limited` for everyone**: many users behind one IP (raise `RATE_LIMIT_SCALE`), or `TRUSTED_PROXIES` doesn't match your proxy so all users look like one.
- **"A direct connection could not be made and the relay is disabled"**: you set `RELAY=off` and the peers need relaying. Re-enable it or add TURN.
- **Works on Wi-Fi, fails on mobile data**: that's what the relay (on by default) and TURN are for. Check `/api/config` shows `"relay":true`.
- **Browser console shows `Content Security Policy` errors**: something in front is rewriting responses or stripping headers. The app sets its own CSP; don't override it.
- **Downloads of large files fail in Safari**: Safari buffers in memory; use Chrome, Firefox, Edge or the CLI.
- **`connection refused` from your proxy on a different host**: the ports bind to `127.0.0.1` only. If the proxy lives elsewhere, change the `ports:` mapping and firewall it so only the proxy can reach it, and set `TRUSTED_PROXIES` to the proxy's address.
- **Two devices on one Wi-Fi don't see each other**: compare the `ip` of their `nearby joined` log lines. One IPv4 and one IPv6 address: set up "Nearby on dual-stack networks". Different addresses of the same family: a VPN on one of them. Paired devices see each other regardless, and native apps on one network still find each other directly.
- **Everyone gets the VPN hint**: `TRUSTED_PROXIES` doesn't match your proxy (behind Cloudflare, add its ranges), so every client looks like the proxy's address.
- **Logs**: structured JSON on stdout (`docker compose logs warpdrop`). Room codes and secrets are never logged.
