#!/bin/bash
# Deploys the MuslimSalat Discord bot on the GQ server as its own Traefik service on discord.muslimsalat.com,
# beside the MCP server (mcp/deploy/deploy.sh), in the same way.
#
#   deploy.sh IMAGE      starts the new container beside the running one, waits until it is healthy,
#                        then stops the old one (no downtime: both answer commands for a few seconds, and the
#                        reminders move to the new one when the old one releases the lock in /data)
#   deploy.sh - off      removes the bot's containers (its data volume is kept)
#
# It touches nothing of muslimsalat.com's own routes: the host rule is exactly discord.muslimsalat.com, which
# Discord calls at /interactions. Needs on the server: the globalquran network.
# Environment (from GitHub Actions secrets or GitLab CI/CD variables, or by hand from /root/.config/muslimsalat-discord.env:
#   set -a; . /root/.config/muslimsalat-discord.env; set +a; bash deploy.sh muslimsalat-discord:<sha>):
#   DISCORD_TOKEN, DISCORD_APP_ID, DISCORD_PUBLIC_KEY   from the Discord developer portal
#   MUSLIMSALAT_DISCORD_API_KEY   the bot's MuslimSalat key (ms_discord_...), sent as X-API-Key
#   GLOBALQURAN_DISCORD_API_KEY   the bot's Global Quran key (gq_discord_...), sent as X-API-Key
#   SUPPORT_URL      optional: a support server invite, shown in /help
#   TEST_GUILD_ID    optional: a server where commands are registered at once, for testing
set -euo pipefail

IMAGE=${1:?image}
MODE=${2:-live}
NAME=muslimsalat-discord
HOST=${DISCORD_HOST:-discord.muslimsalat.com}
VOLUME=${NAME}-data
APP_LABEL=com.muslimsalat.app=$NAME
running() { docker ps -aq --filter "label=$APP_LABEL"; }

case "$MODE" in
  off) ids=$(running); [ -n "$ids" ] && docker rm -f $ids >/dev/null; echo "$NAME removed (volume $VOLUME kept)"; exit 0 ;;
  live) ;;
  *) echo "unknown mode: $MODE" >&2; exit 1 ;;
esac
for v in DISCORD_TOKEN DISCORD_APP_ID DISCORD_PUBLIC_KEY MUSLIMSALAT_DISCORD_API_KEY GLOBALQURAN_DISCORD_API_KEY; do
  [ -n "${!v:-}" ] || { echo "$v is not set: refusing to deploy." >&2; exit 1; }
done
# Each service has its own key with its own prefix, so a wrong or inherited key can never be used by mistake.
case "$MUSLIMSALAT_DISCORD_API_KEY" in ms_discord_*) ;; *) echo "MUSLIMSALAT_DISCORD_API_KEY does not look like the bot's key (ms_discord_...); refusing." >&2; exit 1 ;; esac
case "$GLOBALQURAN_DISCORD_API_KEY" in gq_discord_*) ;; *) echo "GLOBALQURAN_DISCORD_API_KEY does not look like the bot's key (gq_discord_...); refusing." >&2; exit 1 ;; esac

if [ -n "${REGISTRY_TOKEN:-}" ]; then
  echo "$REGISTRY_TOKEN" | docker login "${REGISTRY:-ghcr.io}" -u "${REGISTRY_USER:-github-actions}" --password-stdin
elif [ -n "${CI_JOB_TOKEN:-}" ]; then
  echo "$CI_JOB_TOKEN" | docker login registry.gitlab.com -u gitlab-ci-token --password-stdin
fi
# an image built on the server itself (docker build <repo url>) is used as it is
docker image inspect "$IMAGE" >/dev/null 2>&1 || docker pull "$IMAGE"
# the CI token is short-lived: do not leave it in the server's docker config
[ -n "${REGISTRY_TOKEN:-}" ] && docker logout "${REGISTRY:-ghcr.io}" >/dev/null 2>&1 || true
docker volume create "$VOLUME" >/dev/null
# the image runs as uid 1001; a new volume belongs to root
docker run --rm -v "$VOLUME:/data" alpine:latest chown 1001:1001 /data

env_file=$(mktemp)
trap 'rm -f "$env_file"' EXIT
chmod 600 "$env_file"
{
  echo "DISCORD_TOKEN=$DISCORD_TOKEN"
  echo "DISCORD_APP_ID=$DISCORD_APP_ID"
  echo "DISCORD_PUBLIC_KEY=$DISCORD_PUBLIC_KEY"
  echo "MUSLIMSALAT_API_KEY=$MUSLIMSALAT_DISCORD_API_KEY"
  echo "MUSLIMSALAT_API_URL=https://muslimsalat.com"
  echo "GLOBALQURAN_API_KEY=$GLOBALQURAN_DISCORD_API_KEY"
  echo "GLOBALQURAN_API_URL=https://api.globalquran.com"
  [ -n "${SUPPORT_URL:-}" ] && echo "SUPPORT_URL=$SUPPORT_URL"
  [ -n "${TEST_GUILD_ID:-}" ] && echo "TEST_GUILD_ID=$TEST_GUILD_ID"
  true
} > "$env_file"

# check a candidate before touching the running one (it serves health only: no gateway, no reminders)
docker rm -f "$NAME-next" 2>/dev/null || true
docker run -d --name "$NAME-next" --network globalquran --env-file "$env_file" -e REMINDERS=0 -e REGISTER_COMMANDS=0 -e GATEWAY=0 \
  -v "$VOLUME:/data" "$IMAGE" >/dev/null
ok=
until_s=$((SECONDS + 60))
while [ $SECONDS -lt $until_s ]; do
  if docker exec "$NAME-next" curl -fs -m 10 http://localhost:8080/health >/dev/null; then ok=1; break; fi
  sleep 2
done
if [ -z "$ok" ]; then
  docker logs --tail 50 "$NAME-next" || true
  docker rm -f "$NAME-next" >/dev/null
  echo "The new container failed its check; nothing was changed." >&2
  exit 1
fi
docker rm -f "$NAME-next" >/dev/null

rule="Host(\`$HOST\`)"
labels=(--label "$APP_LABEL" --label traefik.enable=true --label "traefik.http.services.$NAME.loadbalancer.server.port=8080")
for ep in web websecure; do
  labels+=(--label "traefik.http.routers.$NAME-$ep.rule=$rule" --label "traefik.http.routers.$NAME-$ep.entrypoints=$ep" --label "traefik.http.routers.$NAME-$ep.service=$NAME")
done
labels+=(--label "traefik.http.routers.$NAME-websecure.tls=true")
health=(--health-cmd "curl -fs http://localhost:8080/health" --health-interval 5s --health-timeout 3s --health-retries 3 --health-start-period 10s --stop-timeout 30)

old=$(running)
new="$NAME-$(date -u +%Y%m%d%H%M%S)"
docker run -d --name "$new" --restart unless-stopped --network globalquran --env-file "$env_file" -v "$VOLUME:/data" \
  "${labels[@]}" "${health[@]}" "$IMAGE" >/dev/null
ok=
for _ in $(seq 1 30); do
  if [ "$(docker inspect -f '{{.State.Health.Status}}' "$new" 2>/dev/null)" = healthy ]; then ok=1; break; fi
  sleep 2
done
if [ -z "$ok" ]; then
  docker logs --tail 50 "$new" || true
  docker rm -f "$new" >/dev/null
  echo "The new container did not become healthy; it was removed and nothing else changed." >&2
  exit 1
fi
if [ -n "$old" ]; then
  sleep 5 # let Traefik pick up the new container
  docker stop $old >/dev/null # SIGTERM: it finishes posting, closes the gateway and releases the lock
  docker rm $old >/dev/null
fi
# the new container now holds the lock: it posts the reminders and keeps the gateway
for _ in $(seq 1 15); do
  if docker exec "$new" curl -fs http://localhost:8080/health | grep -q '"reminders_here":true'; then
    echo "$NAME is running as $new on $HOST and posts the reminders"; exit 0
  fi
  sleep 2
done
echo "$NAME is running as $new on $HOST, but has not taken over the reminders yet; check: docker logs $new" >&2
exit 1
