# Free ($0/month) CNCF / FOSS Hosting & Mobile PWA Guide

Gix compiles the **exact native Gio desktop/mobile UI** (`cmd/gix`) to **WebAssembly** (`gix.wasm` + pre-gzipped `gix.wasm.gz`) inside the Docker image and serves it directly from `gix-server` (`/`), with a lightweight fallback at `/lite`. Once served over HTTPS you get the identical GPU-rendered Gix app (16 languages, interactive map, blur callouts, trend charts, Control Panel + FOCUS charts, native browser GPS) on **iOS, Android, and desktop browsers** without an Apple Developer account (\$99/yr) or Play Store setup.

## Option A — Oracle Cloud Always Free (ARM Ampere, $0/month forever)

Oracle Cloud's Always Free tier provides up to **4 ARM OCPUs + 24 GB RAM + 200 GB storage** at `$0/month` — more than enough for the entire Gix stack (plus optional **k3s + OpenCost + Grafana**).

1. Create an Ubuntu 24.04 ARM64 VM (`VM.Standard.A1.Flex`, e.g. 2 OCPU / 12 GB RAM) and open ports `80` and `443` in the VCN Security List (and `ufw allow 80,443/tcp`).
2. Install Docker (or Podman) and clone Gix:
   ```bash
   git clone https://github.com/Niutaq/Gix.git
   cd Gix
   cp .env.example .env
   ```
3. Edit `.env` for production:
   ```bash
   POSTGRES_PASSWORD=<generate-strong-password>
   GIX_API_KEY=<openssl rand -hex 32>
   GIX_DOMAIN=gix.yourdomain.com
   GIX_CORS_ORIGINS=https://gix.yourdomain.com
   # Optional: enable Gemini Decision 1 zero-output-token routing
   # GEMINI_API_KEY=...
   ```
4. Start the stack with automatic Let's Encrypt HTTPS (**Caddy**):
   ```bash
   docker compose -f deploy/foss/docker-compose.prod.yml --env-file .env --profile caddy up -d --build
   ```

> Want full CNCF Kubernetes FinOps on the same VM? Install single-node **k3s** (`curl -sfL https://get.k3s.io | sh -`) and deploy `charts/gix` + `k8s/finops/` (Prometheus + OpenCost + Grafana).

## Option B — Zero Open Ports with Cloudflare Tunnel ($0/month)

Ideal if you want to host Gix on a home Linux box, mini-PC, or Raspberry Pi without exposing any port or needing a static IP:

1. Create a free Tunnel in Cloudflare Zero Trust → point a hostname (e.g. `gix.yourdomain.com`) to `http://app:8080`.
2. Add `CLOUDFLARE_TUNNEL_TOKEN=<your-token>` and a strong `GIX_API_KEY` to `.env`.
3. Launch:
   ```bash
   docker compose -f deploy/foss/docker-compose.prod.yml --env-file .env --profile tunnel up -d --build
   ```

## Install Gix on Mobile (iOS & Android)

1. Open `https://gix.yourdomain.com` on your phone (HTTPS is required for real GPS + PWA install).
2. **iPhone (Safari)**: tap **Share** → **Add to Home Screen**.
3. **Android (Chrome / Brave)**: tap **Install app** (or menu → **Add to Home screen**).
4. Tap **Locate GPS** to use your phone's real GPS for exact `km` distances to every Polish cantor.
