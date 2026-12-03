## 24. Deploy, configurazione e operatività

### 24.1 Comandi del binario

```
arenile serve                 # avvia il server (esegue le migrazioni se ARENILE_AUTO_MIGRATE=true)
arenile migrate up|status
arenile admin create          # crea il primo utente owner
arenile seed demo             # carica uno stabilimento dimostrativo completo
arenile backup --out FILE     # backup consistente (SQLite: VACUUM INTO; Postgres: indica pg_dump)
arenile restore --in FILE
arenile version
```

### 24.2 Dockerfile (multi-stage)

```dockerfile
# 1. Frontend
FROM node:22-alpine AS web
WORKDIR /src
COPY web/package.json web/package-lock.json ./web/
RUN cd web && npm ci
COPY web ./web
COPY api ./api
RUN cd web && npm run build          # produce web/admin/dist e web/booking/dist

# 2. Backend
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/admin/dist   ./internal/http/static/admin
COPY --from=web /src/web/booking/dist ./internal/http/static/booking
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" -o /out/arenile ./cmd/arenile

# 3. Runtime
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/arenile /arenile
VOLUME ["/data"]
ENV ARENILE_DATA_DIR=/data ARENILE_ADDR=:8080
EXPOSE 8080
HEALTHCHECK NONE
USER nonroot
ENTRYPOINT ["/arenile", "serve"]
```

> Le versioni delle immagini di base vanno allineate all'ultima stabile al momento del rilascio. L'healthcheck è demandato all'orchestratore tramite `/healthz` perché l'immagine distroless non contiene `curl`.

### 24.3 docker-compose.yml (installazione standard)

```yaml
services:
  arenile:
    image: ghcr.io/coste360/arenile:latest
    restart: unless-stopped
    ports:
      - "8080:8080"
    volumes:
      - arenile-data:/data
    environment:
      ARENILE_BASE_URL: "https://prenota.mio-lido.it"
      ARENILE_SECRET_KEY: "${ARENILE_SECRET_KEY}"
      ARENILE_SMTP_URL: "${ARENILE_SMTP_URL}"
volumes:
  arenile-data:
```

Variante `docker-compose.postgres.yml` con servizio PostgreSQL e `DATABASE_URL`.

### 24.4 Variabili d'ambiente

| Variabile | Default | Descrizione |
|---|---|---|
| `ARENILE_ADDR` | `:8080` | Indirizzo di ascolto |
| `ARENILE_BASE_URL` | — | URL pubblico, obbligatorio in produzione |
| `ARENILE_DATA_DIR` | `/data` | Database SQLite, file caricati, backup |
| `DATABASE_URL` | vuoto | Se valorizzato con `postgres://`, usa PostgreSQL |
| `ARENILE_SECRET_KEY` | — | Chiave di cifratura (32 byte base64); generata e mostrata al primo avvio se assente in sviluppo |
| `ARENILE_AUTO_MIGRATE` | `true` | |
| `ARENILE_TLS_AUTOCERT_DOMAINS` | vuoto | Abilita certificati automatici |
| `ARENILE_SMTP_URL` | vuoto | `smtp://user:pass@host:587` |
| `ARENILE_MAIL_FROM` | — | |
| `ARENILE_HOLD_TTL` | `10m` | |
| `ARENILE_SESSION_IDLE_TIMEOUT` | `168h` | Uscita dal pannello dopo questo tempo senza attività dell'utente, da `15m` a `720h`; gli aggiornamenti automatici del pannello e il flusso di eventi non contano (ADR 0031) |
| `ARENILE_LOG_LEVEL` | `info` | |
| `ARENILE_TRUSTED_PROXIES` | vuoto | CIDR dei proxy per l'IP reale |
| `ARENILE_REQUIRE_TOTP_FOR_OWNERS` | `false` | |
| `ARENILE_TELEMETRY` | `false` | Nessuna telemetria di default |
| `ARENILE_UPDATE_CHECK` | `true` | Avviso di nuova versione nel pannello (ADR 0025): un GET al giorno del file pubblico dell'ultima versione, con solo versione, edizione e sistema nell'User-Agent. Non è telemetria. `false` = nessuna chiamata di rete |
| `ARENILE_UPDATE_URL` | `https://updates.coste360.it/arenile/latest.json` | File letto dal controllo della nuova versione (server e app desktop), per esempio un mirror interno |
| `ARENILE_DEMO_PAIRING_USER` | vuoto | Solo per un'istanza dimostrativa: email dell'utente a cui `POST /api/device/v1/demo-pairing` intesta i codici di abbinamento (il pulsante "Prova la demo" dell'app, sezione 29.2). Va impostata insieme a `ARENILE_DEMO_PAIRING_ESTABLISHMENT`; vuota, l'endpoint risponde `404` |
| `ARENILE_DEMO_PAIRING_ESTABLISHMENT` | vuoto | Slug dello stabilimento dimostrativo, in cui l'utente sopra deve avere un ruolo attivo di cassiere, staff di spiaggia o sola lettura (quello che riceve il dispositivo); con un titolare o un gestore l'endpoint resta disattivato |
| `ARENILE_INSTALL` | `binary` | `docker` nell'immagine ufficiale (impostato dall'immagine, non dall'operatore): l'avviso propone `docker compose pull` invece del download |
| `ARENILE_DEV` | `false` | Modalità sviluppo (ADR 0006): `ARENILE_BASE_URL` facoltativo, chiave generata in `dev-secret.key`. Mai in produzione |
| `ARENILE_EDITION` | `server` | `desktop`: profilo loopback dell'app desktop (sezione 29.1), impostato dal launcher e non dall'operatore. `ARENILE_BASE_URL` facoltativo, cookie senza `Secure` su `http://127.0.0.1` ma con `Secure` sulle richieste TLS della rete locale; nessun comportamento di sviluppo |
| `ARENILE_BOOTSTRAP_OWNER_EMAIL`, `_NAME`, `_ORG` | vuoto | Primo owner creato da `serve` solo se non esistono utenti (ADR 0006); richiedono `ARENILE_ADMIN_PASSWORD` |
| `ARENILE_ADMIN_PASSWORD` | vuoto | Password per il primo owner o per `admin create` non interattivo |
| `ARENILE_WEBHOOKS_ALLOW_PRIVATE` | `true` con `ARENILE_DEV`, altrimenti `false` | Permette ai webhook in uscita di raggiungere loopback e reti private (prove locali, LAN). Link-local e metadati cloud restano sempre bloccati (spec 22, INV-63) |

### 24.5 Operatività

- `/healthz` (processo vivo) e `/readyz` (database raggiungibile, migrazioni allineate).
- `/metrics` in formato Prometheus, disattivato di default, protetto da token.
- Backup automatico giornaliero opzionale nel data dir con retention configurabile (SQLite).
- Aggiornamento: `docker compose pull && docker compose up -d`; migrazioni sempre compatibili in avanti; note di aggiornamento nel changelog per ogni versione minore.
- Template one-click per Coolify e CapRover; documentazione per VPS e per Raspberry Pi (build `arm64`).
- Immagini multi-architettura `amd64` e `arm64` pubblicate su GitHub Container Registry.

---

