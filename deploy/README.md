# Running chatradar

Docker Desktop with WSL2 on Windows. Every command is for PowerShell and is run from the folder `deploy/`.
With 16 GB of RAM give WSL about 11: `memory=11GB` under `[wsl2]` in `%USERPROFILE%\.wslconfig`, then `wsl --shutdown`.

## 1. Settings and secrets

```powershell
Copy-Item .env.example .env        # then edit it: ARCHIVE_PATH, BACKUP_PATH and CHATRADAR_OWNER_IDS at least
New-Item -ItemType Directory -Force C:/chatradar/archive    # the ARCHIVE_PATH from .env
New-Item -ItemType Directory -Force C:/chatradar/backups    # the BACKUP_PATH from .env
```

| File in `secrets/`       | What is in it                                                                       |
| ------------------------ | ----------------------------------------------------------------------------------- |
| `postgres_password`      | the password of the database, generated                                             |
| `database_url`           | `postgres://chatradar:<that password>@postgres:5432/chatradar?sslmode=disable`      |
| `internal_token`         | the token between the services, generated                                           |
| `mcp_token`              | the token for MCP clients of the agent, generated; an empty file switches MCP off   |
| `tg_api_id`, `tg_api_hash` | from <https://my.telegram.org>, "API development tools"                           |
| `bot_token`              | from [@BotFather](https://t.me/BotFather)                                           |
| `llm_api_key`            | the key of the cloud model; an empty file when there is none                        |
| `llm2_api_key`, `llm3_api_key` | the keys of the spare cloud models; empty files when there are none          |

All ten files must exist. The commands write them without the byte-order mark that `Out-File` would add. Run them
once: Postgres remembers the password it was created with.

```powershell
$dir = "$PWD\secrets"
New-Item -ItemType Directory -Force $dir | Out-Null
icacls $dir /inheritance:r /grant:r "${env:USERNAME}:(OI)(CI)F"

function Save-Secret($name, $value) { [IO.File]::WriteAllText("$dir\$name", $value) }
function New-Token {
  $bytes = New-Object byte[] 32
  [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
  -join ($bytes | ForEach-Object { $_.ToString('x2') })
}

$password = New-Token
Save-Secret postgres_password $password
Save-Secret database_url "postgres://chatradar:$password@postgres:5432/chatradar?sslmode=disable"
Save-Secret internal_token (New-Token)
Save-Secret mcp_token (New-Token)
foreach ($name in 'tg_api_id', 'tg_api_hash', 'bot_token', 'llm_api_key', 'llm2_api_key', 'llm3_api_key') { Save-Secret $name (Read-Host $name) }
```

## 2. First start

```powershell
docker compose build
docker compose up -d
docker compose ps
docker compose logs -f --tail 50 collector
```

Start with `COMPOSE_PROFILES=core`; when that works, add `ai`, then `media`, and build and start again. For
the NVIDIA card uncomment `COMPOSE_FILE` in `.env`. The enricher and the transcriber download their models by
themselves, a few gigabytes; the one of Ollama is downloaded by hand:

```powershell
docker compose exec ollama ollama pull qwen3-vl:4b-instruct    # the CHATRADAR_LOCAL_LLM_MODEL from .env
```

## 3. Signing in to Telegram

```powershell
docker compose exec control-api hdctl telegram login
```

It asks for the phone number, the code Telegram sends and the password of two-step verification. The session is kept
in the volume `chatradar_telegram-session`: whoever has it has the account.

## 4. Updating

```powershell
git pull
docker compose build --pull
docker compose up -d
```

After a change in `.env` run `docker compose up -d`; after a change of a secret, `docker compose up -d --force-recreate`.

## 5. The database: dump and restore

The archive is the source of truth, but the chats, settings, interests and digests are only in Postgres. So
`control-api` makes a dump of the whole database every night at 03:00, or after the computer wakes up, into the folder
`BACKUP_PATH`: `chatradar-20261222-060000.dump`, with the time in UTC. The newest 14 stay (`CHATRADAR_BACKUP_KEEP`), the
older ones are removed; other files in the folder are not touched. When a dump fails, the bot tells.

```powershell
docker compose exec control-api hdctl backup now     # one more, in the background
docker compose exec control-api hdctl backup list
docker compose exec control-api hdctl jobs set backup "cron=30 4 * * *"    # another time; enabled=false switches it off
```

A dump on the same disk does not survive the disk: copy the folder to another one from time to time. The dumps hold the
messages of other people, so keep the copies as private as the archive.

```powershell
robocopy C:\chatradar\backups E:\chatradar-backups chatradar-*.dump    # only the new ones; the old copies stay
```

A restore **replaces the whole database** with the dump, and what was changed after it is lost. Take the file from the
folder; the search index is built anew, which takes a while:

```powershell
docker compose stop
docker compose up -d --wait postgres
docker compose cp C:/chatradar/backups/chatradar-20261222-060000.dump postgres:/tmp/chatradar.dump
docker compose exec postgres dropdb -U chatradar --if-exists chatradar
docker compose exec postgres createdb -U chatradar chatradar
docker compose exec postgres pg_restore -U chatradar -d chatradar --exit-on-error /tmp/chatradar.dump
docker compose exec postgres rm /tmp/chatradar.dump
docker compose up -d
```

`docker compose down` keeps the data; with `-v` it deletes the volumes: the database, the Telegram session, the models.
