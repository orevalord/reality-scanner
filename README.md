# reality-scanner

Find IPv4 hosts and domains that are compatible with **VLESS + XHTTP + REALITY** clients.

`reality-scanner` is a single statically linked Go binary. It scans a `/24` subnet (or a target IP/CIDR), verifies TLS 1.3 + X25519 + ALPN `h2`, detects `HelloRetryRequest` incompatibilities, filters foreign REALITY proxies and subnet proxies, classifies the page, checks Google and Yandex indexation, and ranks candidates by score.

## Build

Requires [Go 1.22 or newer](https://go.dev/dl/) and `git`. The scanner is written in pure Go, so `CGO_ENABLED=0` produces a single statically linked binary with no runtime dependencies.

### Windows

Clone the repository and build in PowerShell:

```powershell
git clone https://github.com/orevalord/reality-scanner.git
cd reality-scanner
$env:CGO_ENABLED = "0"
go build -o reality-scanner.exe .
.\reality-scanner.exe --help
```

In `cmd.exe`, use `set` instead of the PowerShell assignment:

```bat
git clone https://github.com/orevalord/reality-scanner.git
cd reality-scanner
set CGO_ENABLED=0
go build -o reality-scanner.exe .
reality-scanner.exe --help
```

### Linux

```bash
git clone https://github.com/orevalord/reality-scanner.git
cd reality-scanner
CGO_ENABLED=0 go build -o reality-scanner .
./reality-scanner --help
```

If you already have the source directory, skip `git clone` and run the build commands inside it. Dependencies are downloaded automatically on the first build; `go mod download` can be run beforehand.

### Cross-compilation

Because the scanner does not use cgo, you can build for another OS and architecture without a C toolchain.

Linux (`amd64`) from Windows PowerShell:

```powershell
$env:GOOS = "linux"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "0"
go build -o reality-scanner-linux-amd64 .
```

Linux (`amd64`) from Linux or macOS:

```bash
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o reality-scanner-linux-amd64 .
```

Windows (`amd64`) from Linux or macOS:

```bash
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o reality-scanner.exe .
```

Replace `amd64` with `arm64` for ARM-based machines and servers.

The program uses these modules:

- `github.com/refraction-networking/utls` for the Chrome ClientHello and HRR detection;
- `golang.org/x/net/http2` for strict HTTP/2 checks;
- `golang.org/x/term` for terminal detection.

## Usage

```bash
# Detect the external IPv4 address and scan its /24
./reality-scanner

# Scan one /24 subnet (254 hosts)
./reality-scanner --target 89.110.94.0/24 --thread 16

# Scan a larger CIDR: /16 has 65,534 hosts, /8 has 16,777,214 hosts
./reality-scanner --target 89.110.0.0/16 --thread 64

# Scan an arbitrary IPv4 range (inclusive)
./reality-scanner --target 89.110.94.10-89.110.94.200 --thread 32

# Scan several addresses, CIDRs, and ranges in one run
./reality-scanner --target 89.110.94.0/24,89.110.95.10-89.110.95.50 --thread 32

# Scan adjacent /24 subnets around the detected address
./reality-scanner --expand 1 --thread 32 --top 50

# Scan only one address and include filtered entries
./reality-scanner --target 89.110.94.83 --all

# Save full results
./reality-scanner --target 89.110.94.0/24 --csv results.csv --json results.json
```

On Windows, run `.\reality-scanner.exe` with the same flags.

## Flags

| Flag | Type | Default | Description |
|---|---|---|---|
| `--target` | string | `""` | IPv4 address, CIDR, inclusive range `A-B`, or comma-separated list of them. Empty means auto-detect. |
| `--expand` | int | `0` | With auto-detect, number of adjacent `/24` subnets to scan in both directions. |
| `--thread` | int | `16` | Number of concurrent workers. Range: `1` to `512`. |
| `--timeout` | int | `3000` | Network timeout in milliseconds. |
| `--top` | int | `50` | Rows in the terminal table. `0` shows all rows. |
| `--port` | int | `443` | Target TCP port. |
| `--all` | bool | `false` | Include `FOREIGN_REALITY`, `SUBNET_PROXY`, `HRR_UNSUPPORTED`, `SELF_SIGNED`, and `ERROR_PAGE` entries. Disables deduplication. |
| `--csv` | string | `""` | Write full results to a CSV file. |
| `--json` | string | `""` | Write full results to a JSON file. |
| `--no-index` | bool | `false` | Disable Google and Yandex index checks. No index bonus is applied. |
| `--google-key` | string | `$GOOGLE_API_KEY` | Google Custom Search API key. |
| `--google-cx` | string | `$GOOGLE_CSE_ID` | Google Programmable Search Engine ID (`cx`). |
| `--yandex-key` | string | `$YANDEX_SEARCH_API_KEY` | Yandex Cloud Search API v2 key. |
| `--yandex-folder` | string | `$YANDEX_FOLDER_ID` | Yandex Cloud folder ID. |

### Scanning larger ranges

`--target` accepts any IPv4 prefix, not only `/24`. The scanner streams addresses from the ranges, so a large subnet does not allocate memory per address:

| Target | Addresses scanned |
|---|---:|
| `89.110.94.0/24` | 254 |
| `89.110.0.0/16` | 65,534 |
| `89.0.0.0/8` | 16,777,214 |
| `0.0.0.0/0` | 4,294,967,294 |

Overlapping or duplicate ranges are merged automatically. Large scans take time proportional to the number of addresses; raise `--thread` (up to `512`) or lower `--timeout` for faster sweeps. Only IPv4 is supported.

### Index check setup

Direct requests to the public Google and Yandex search pages are frequently blocked by bot protection: Google returns a JavaScript challenge or `429 /sorry`, and Yandex redirects to a captcha. The scanner reports these cases as `UNKNOWN` (shown as `?` in the `INDEX` column), never as `NOT_INDEXED`. Without API credentials the scanner tries the public HTML pages as a fallback and prints a warning that it is doing so.

For reliable index checks, configure official APIs:

- **Google Custom Search JSON API** — create an API key and a Programmable Search Engine configured to search the entire web. Set `GOOGLE_API_KEY` and `GOOGLE_CSE_ID` (or pass `--google-key` and `--google-cx`). The free quota is limited (100 queries per day by default).
- **Yandex Search API v2 (Yandex Cloud)** — create a service account with the `search-api.webSearch.user` role, an API key, and note the folder ID. Set `YANDEX_SEARCH_API_KEY` and `YANDEX_FOLDER_ID` (or pass `--yandex-key` and `--yandex-folder`). The scanner respects the synchronous limit of 1 request per second.

Environment variables are preferable to command-line flags because flags may be visible in the process list. When only one engine is configured, the other still uses the HTML fallback. Use `--no-index` to skip index checks entirely.

## How it works

1. **Target list.** The program parses `--target` as a list of IPv4 addresses, CIDRs, and inclusive `A-B` ranges, then merges overlapping and adjacent ranges. If `--target` is empty, it detects the external IPv4 address through `https://api.ipify.org` with `https://ifconfig.me/ip` as a fallback, then builds the base `/24` and optionally adds adjacent `/24` subnets.
2. **TLS discovery.** Each worker performs a TLS 1.3 handshake with X25519 and ALPN `["h2", "http/1.1"]`, and requires ALPN `h2`. It extracts the leaf certificate SANs and Common Name. Wildcard names are used only when no concrete name exists.
3. **DNS anti-REALITY filter.** The program resolves the A and AAAA records of every extracted domain:
   - `EXACT` — the scanned IP is in the A records; the candidate continues.
   - `SUBNET` — an A record is in the same `/24`, but not on the scanned IP; the candidate becomes `SUBNET_PROXY`.
   - `MISMATCH` — no A record is in the `/24`; the candidate becomes `FOREIGN_REALITY`.
   - `has_ipv6` is set when at least one AAAA record exists.
4. **uTLS Chrome handshake.** For `EXACT` candidates, the program opens a TCP connection to the scanned IP and performs a Chrome uTLS handshake with the domain as SNI. It records the raw server bytes and checks the RFC 8446 `HelloRetryRequest` random. A detected HRR produces `HRR_UNSUPPORTED`. Otherwise, the program verifies TLS 1.3, ALPN `h2`, and the certificate chain against the system roots. A failed chain produces `SELF_SIGNED`.
5. **HTTP/2 and production signals.** Valid candidates receive `GET https://<domain>/` over `http2.Transport` dialing the scanned IP, with redirects disabled. The program reads the status, `Location`, `Set-Cookie`, `X-Powered-By`, and the first 64 KB of the body. It also requests `/robots.txt`. It collects:
   - `L` — at least 5 unique internal links;
   - `R` — `robots.txt` returns `200` with a non-empty `text/plain` body;
   - `C` — a CMS, analytics, or SEO marker is present;
   - `K` — `Set-Cookie` or `X-Powered-By` is present.
6. **Index check.** For candidates with a valid certificate, the program checks whether the domain is indexed in Google and Yandex. When API credentials are configured it uses the Google Custom Search JSON API and Yandex Search API v2 (`site:<domain>` query). Otherwise it falls back to the public search pages (`https://www.google.com/search?q=site:<domain>&gbv=1` and `https://yandex.ru/search/?text=site:<domain>`). Each engine gets one of three states:
   - `INDEXED` — the search results contain a link to the domain or its subdomain;
   - `NOT_INDEXED` — the search API or page explicitly reports no results;
   - `UNKNOWN` — captcha, JS challenge, consent/redirect, HTTP error, timeout, or unrecognized response.

   `UNKNOWN` is never treated as indexed. Index lookups are cached per domain and limited to four concurrent requests; Yandex API requests are spaced at least one second apart. Pass `--no-index` to skip these external requests.
7. **Deduplication.** Without `--all`, variants are grouped by `(IP, root domain)` where the root domain is the domain without a leading `www.`. The program keeps the highest score, then the lowest RTT, then the non-`www` name. With `--all`, all variants are kept.

## Categories

`FOREIGN_REALITY`, `SUBNET_PROXY`, `HRR_UNSUPPORTED`, `SELF_SIGNED`, `REDIRECT`, `ERROR_PAGE`, `STUB_PAGE`, `SUSPECT_STUB`, `LIVE_SITE`.

A page is `STUB_PAGE` when the status is `200` and at least one of these conditions is true:

- a stub signature is present (`Welcome to nginx`, `Apache2 Ubuntu Default Page`, `Caddy` on a body smaller than 2048 bytes, `Hestia Control Panel`, `ISPmanager`, `Plesk`, parked-domain text, `Coming soon`, `Under construction`, and the Russian equivalents);
- the body is smaller than 2048 bytes;
- the body has zero `<script`, `<link`, or `<img` references.

A `200` page that is not `STUB_PAGE` is `SUSPECT_STUB` when zero production signals are active. It is `LIVE_SITE` when at least one signal is active.

## Score

The score starts at `0` and is clamped to `0..100`. Indexing in Google or Yandex has the largest single weight (`+40`): a non-indexed candidate can score at most `60` before penalties, while an indexed candidate can reach `100`. The `+40` bonus is awarded once when at least one engine reports `INDEXED`.

| Criterion | Points |
|---|---:|
| Indexed in Google or Yandex (largest weight) | `+40` |
| TLS 1.3 + X25519 + ALPN `h2` + Chrome uTLS without HRR | `+15` |
| DNS `EXACT` | `+15` |
| Valid certificate | `+10` |
| HTTP `200` | `+5` |
| `LIVE_SITE` | `+5` |
| Signal `L` | `+2` |
| Signal `R` | `+2` |
| Signal `C` or `K` | `+2` |
| RTT `<= 50` ms | `+4` |
| `50 < RTT <= 150` ms | `+2` |
| High-risk TLD (`.top`, `.site`, `.shop`, `.online`, `.space`, `.tools`, `.vip`, `.xyz`, `.click`, `.cfd`) | `-10` |
| `SUSPECT_STUB` | `-20` |
| `REDIRECT` | `-25` |
| `STUB_PAGE` | `-35` |
| `ERROR_PAGE` | `-45` |
| `SUBNET_PROXY` | `-50` |
| `SELF_SIGNED` | `-60` |
| `FOREIGN_REALITY` or `HRR_UNSUPPORTED` | final score `0` |

## Output

Progress and status messages are written to `stderr`. The final table is written to `stdout`. The interface uses colors and a spinner when both streams are attached to a terminal.

```text
#    IP               SNI (Domain)   SCORE  CATEGORY   INDEX  HTTP  RTT     SIZE   IPV6  SIGNALS  ISSUER
───  ───────────────  ─────────────  ─────  ─────────  ─────  ────  ──────  ─────  ────  ───────  ─────────────
1    89.110.94.167    arendacomp.ru  100    LIVE_SITE  GY     200   19ms    19KB   NO    LRC      Let's Encrypt
```

The table columns are `#`, `IP`, `SNI (Domain)`, `SCORE`, `CATEGORY`, `INDEX`, `HTTP`, `RTT`, `SIZE`, `IPV6`, `SIGNALS`, and `ISSUER`. The `INDEX` column shows `G` (Google only), `Y` (Yandex only), `GY` (both), `-` (not indexed in either engine), or `?` (unknown or checks disabled).

The CSV and JSON files contain every candidate after deduplication (all variants when `--all` is set), including entries that the terminal filter hides. The fields are:

```text
ip,domain,score,category,dns_match,hrr_detected,has_ipv6,http_status,rtt_ms,body_bytes,google_index,yandex_index,signals,title,issuer,redirect_location
```

`google_index` and `yandex_index` contain `INDEXED`, `NOT_INDEXED`, or `UNKNOWN`.

## Notes

- The scanner is IPv4-only, as required by the specification.
- The initial TLS discovery uses no SNI. The HTTP/2 analysis connects to the scanned IP, not to whatever the domain currently resolves to.
- `FOREIGN_REALITY` is the anti-REALITY signal: a host presents a certificate for a domain that does not point to that host or to its `/24`.
- `SUBNET_PROXY` is a host that presents a certificate for a domain hosted on a neighbor IP in the same `/24`.
- The Chrome fingerprint is provided by uTLS `HelloChrome_Auto` (Chrome 120 in uTLS v1.6.7).
- Google and Yandex block automated requests to their public search pages with a JS challenge or captcha, so the HTML fallback usually returns `UNKNOWN`. Configure `GOOGLE_API_KEY`/`GOOGLE_CSE_ID` and `YANDEX_SEARCH_API_KEY`/`YANDEX_FOLDER_ID` for reliable index checks. Use `--no-index` to skip these requests entirely. Standard `HTTP_PROXY`/`HTTPS_PROXY` environment variables are honored by the HTTP client.
