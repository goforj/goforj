# Shared ingress for Compose deployments

**Fresh managed deployments use [GoForj Ingress v0.1.0](https://github.com/goforj/ingress/releases/tag/v0.1.0) with NGINX. Existing managed Caddy hosts keep their proxy and certificate data.** NGINX served the most HTTP/1.1 requests in the median run, had the lowest measured CPU and memory use at 10,000 requests per second, and handled ACME in the standard image. HAProxy had similar throughput and slightly better HTTP/1.1 tail latency at that load. At 10,000 requests per second, NGINX used roughly half the memory of HAProxy in both protocol tests.

Keep one managed implementation for new installations. Run `forj deploy --domain example.com`. GoForj owns domain reservations and publishes routes using the stable App network aliases. Each Project has its own ingress network. A host with its own proxy can use `--ingress external`. This design needs no Docker socket in the proxy, extra controller or per-Project proxy.

See the [deployment evidence](compose-deployment-goal.md) for public issuance, certificate persistence, forwarded headers, WebSockets and reload recovery. Follow up with long-lived public renewal and a real deployment with overlapping old and new App containers. Measure the same traffic using the final generated configuration and Docker DNS. A reload that accepts a new hostname does not guarantee continuous service when the old backend disappears. Keep the previous route and container available until the new endpoint passes readiness, then drain the old one. A scheduler or process-local queue needs an explicit handoff before running a second instance.

The measured Caddy fix is independent of that decision. It preserves the CLI and existing proxy data. No live deployment changes proxy or certificate store.

## Throughput and resource use

Median successful HTTPS requests per second across three HTTP/1.1 trials per cell. The last three columns compare 50 Apps at a fixed 10,000 requests per second, also over three trials.

| Proxy | 1 App | 10 Apps | 50 Apps | p99 at 10k | CPU cores at 10k | MiB at 10k |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| NGINX 1.30.9 | 89,304 | 90,693 | 81,203 | 1.58 ms | 0.29 | 15.3 |
| HAProxy 3.4.10 | 88,108 | 89,241 | 76,951 | 1.57 ms | 0.34 | 30.9 |
| Traefik 3.8.3 | 53,167 | 50,561 | 45,252 | 1.65 ms | 0.58 | 71.2 |
| Caddy 2.11.9 with 128 idle connections per upstream | 38,439 | 34,913 | 31,465 | 1.85 ms | 0.83 | 41.7 |

The 50-App throughput ranges were 80,324 to 81,434 for NGINX, 74,611 to 83,989 for HAProxy, 45,126 to 45,384 for Traefik and 30,937 to 31,510 for tuned Caddy. The NGINX and HAProxy ranges overlap. All four passed all 150,000 measured requests per proxy in the fixed-rate HTTP/1.1 trials.

## Changes under load

Each proxy served 2,000 requests per second for seven seconds while adding a 51st hostname to an existing App. The test checked that the hostname did not serve the App response before the change and did serve it afterward. All 14,000 requests per proxy succeeded. A fresh certificate was unnecessary because the wildcard covered the hostname.

| Proxy | Time until the new route served the App | Failed requests during a separate restart of App 50 | Failures across the other 49 Apps |
| --- | ---: | ---: | ---: |
| NGINX | 130 ms | 1 | 0 |
| HAProxy | 86 ms | 0 | 0 |
| Traefik | 117 ms | 1 | 0 |
| Caddy | 88 ms | 1 | 0 |

These are single observations. Timing includes config generation, notification and polling. The restart kept the backend IP and shared 14,000 requests across all 50 Apps. A zero in this sample does not establish continuous availability.

See the [per-trial measurements](compose-ingress.csv). Use the `pool-results` rows for Caddy, fixed-rate comparisons at 10,000 requests per second, and all change and restart timings. The earlier NGINX configuration could serve the first App for an unknown hostname, so its first route timing is invalid.

## HTTP/2 across 50 Apps

The clients verified the HTTP version on each response. The throughput column reports the median of three trials. Each fixed-rate column comes from one five-second trial at 10,000 requests per second. All responses passed.

| Proxy | Successful requests/s | p99 at 10k | CPU cores at 10k | MiB at 10k |
| --- | ---: | ---: | ---: | ---: |
| HAProxy | 78,987 | 1.51 ms | 0.35 | 30.3 |
| NGINX | 78,080 | 1.51 ms | 0.29 | 16.2 |
| Traefik | 33,004 | 1.99 ms | 0.91 | 69.1 |
| Caddy | 23,114 | 2.41 ms | 1.07 | 37.4 |

HAProxy had the lowest p99 under saturation. At equal load the two leading proxies had nearly identical p99. The 1.2% difference in median HTTP/2 throughput carries less weight in this decision than the resource cost and the certificate lifecycle.

## Host capacity

Before increasing proxy capacity, check Docker address space. With only the built-in networks left on the guest, Docker allocated 30 automatic bridges and rejected the 31st. The current managed layout consumes a private bridge and an ingress bridge per Compose Project. That guest could therefore fit 15 such Projects using those defaults. Multiple Apps in one Project can share the private bridge.

In a separate capacity test, a guest-only address pool split a free /16 into /24 networks. Docker allocated 100 bridges for 50 pairs. The traffic tests used explicit subnets and one ingress bridge per App. The 100-bridge check measured allocation only.

A fresh-host preflight should report likely network capacity. On existing hosts, leave [Docker address pools](https://docs.docker.com/engine/network/) under operator control. The range must fit the host’s LAN, VPN and other routes. Changing daemon settings can interrupt other deployments.

## What the lab measured

On December 24, 2026, a disposable Debian 13.7 amd64 VM ran Docker 26.1.5, six virtual CPUs and 16 GiB of memory. The proxy, GoForj containers and Go 1.27 load generator each had a separate pair of CPUs. All shared the VM kernel and network stack. Fifty containers ran the same generated GoForj web API binary. Each had its own Docker bridge with an explicit subnet. The proxy joined one, ten and then fifty networks.

The client kept 100 workers distributed evenly across hostnames. A success required a verified TLS connection using the selected HTTP version, status 200 and the expected body from `/api/v1/hello`. This small response stresses proxy overhead. The load tests used a single wildcard certificate, static upstream IPs, no proxy access logs and persistent HTTP/1.1 upstream connections. They do not model database queries, large responses, WAN latency, frequent TLS handshakes or 50 independent certificate renewals.

After a 1.5-second warmup, each throughput trial ran for five seconds with no rate limit. Fixed-rate trials measured from the scheduled request time, including delays waiting for the client worker. The table reports medians of three runs. CPU is mean proxy core use over the measurement window. Memory is a sample of cgroup usage excluding inactive file cache, taken at the end of each trial. These short runs establish relative capacity on this machine. Use a longer test with production traffic to size a host.

## Connection reuse

In the first Caddy pass, one busy App exhausted available upstream source ports. The proxy logged `cannot assign requested address` with about 28,200 sockets in TIME_WAIT. That state carried over into the ten and fifty App tests. Those results are included in the raw data and excluded from the comparison.

Caddy’s [default idle pool](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy) holds 32 connections per upstream. With the limit set to 128, the same single-App trials sustained 38,255 to 39,051 successful responses per second with zero failures. The generated route in `43ecb455` applied this setting and passed a separate HTTPS probe using a Docker network alias. Existing managed routes pick up the setting on their next deployment. The pool limits idle connections. Larger bursts can still exhaust resources.

Traefik used its file provider and the default pool of 200 for throughput, then 128 in the fixed 10,000 request and HTTP/2 passes. NGINX used two workers, upstream keepalive 128 per worker and a host-specific server block. HAProxy used two threads, HTTP mode and ordered host ACLs. Each proxy ran without access to the Docker socket.

## Operations

The stock NGINX image included the [ACME module](https://nginx.org/en/docs/http/ngx_http_acme_module.html). A separate test used a private ACME authority, a persisted state directory and Docker DNS with a two-second cache. NGINX obtained a trusted lab certificate and served the same serial after restart. When a ready replacement shared the old upstream alias and the old container stopped, the first successful probe arrived 1.12 seconds after the stop completed. Ten later probes succeeded. Route publication and backend replacement need separate tests.

HAProxy’s image reported ACME support. This comparison did not test its certificate lifecycle. GoForj’s existing Caddy deployment has separate [public issuance and lab renewal evidence](compose-deployment-goal.md).
