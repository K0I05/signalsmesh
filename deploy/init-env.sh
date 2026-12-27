#!/bin/sh
# Writes deploy/.env with a new database password and secret key, once.
set -eu
cd "$(dirname "$0")"
[ -f .env ] && exit 0
umask 077
password=$(openssl rand -hex 24)
key=$(openssl rand -base64 32)
# A database from before this file has the old, well-known password.
if docker volume inspect "${COMPOSE_PROJECT_NAME:-deploy}_db-data" >/dev/null 2>&1; then
  password=signalsmesh
  key=
  echo 'There is a database already, so deploy/.env keeps its old password. Change it: see "Running it safely" in the README.' >&2
fi
sed -e "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=$password|" -e "s|^SIGNALSMESH_SECRET_KEY=.*|SIGNALSMESH_SECRET_KEY=$key|" .env.example >.env
echo 'Wrote deploy/.env. Keep it private and in your backups.' >&2
