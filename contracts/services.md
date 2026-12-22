# How the services talk

The contract between the Go and the Python side. Change it here first, then in the code.
Go: `backend/internal/event`, `backend/internal/api`. Python: `python/src/chatradar/common`.

## Services

| Service       | Language | Does                                                          | Postgres | Archive    |
| ------------- | -------- | ------------------------------------------------------------- | -------- | ---------- |
| `collector`   | Python   | Telegram → JSONL archive. Reads Telegram, never writes to it  | no       | read/write |
| `indexer`     | Go       | Archive → Postgres; the only writer of messages, media, links | yes      | read       |
| `analytics`   | Go       | Duplicates, discussions, daily terms, hot topics              | yes      | no         |
| `agent`       | Go       | Search, answers with citations, MCP, digest drafts            | yes      | no         |
| `control-api` | Go       | Chats, settings, schedule, digests, status; runs migrations   | yes      | no         |
| `enricher`    | Python   | Embeddings, relevance to the interests, topic clusters        | yes      | no         |
| `transcriber` | Python   | Voice, video notes, audio → text                              | no       | read       |
| `vision`      | Python   | OCR, picture descriptions, text of documents                  | no       | read       |
| `linker`      | Python   | Text of web pages, YouTube subtitles; guarded against SSRF    | no       | no         |
| `bot`         | Python   | The owner's interface in Telegram, publishes digests          | no       | no         |
| `hdctl`       | Go       | The command line over `control-api` and `agent`               | no       | no         |

## Environment

Every variable starts with `CHATRADAR_`. Any of them may be given as `<NAME>_FILE`, a path to a file with the value.

| Variable                                        | Default                      | Who                                  |
| ----------------------------------------------- | ---------------------------- | ------------------------------------ |
| `LOG_LEVEL`                                     | `info`                       | all                                  |
| `NATS_URL`                                      | `nats://localhost:4222`      | all but `hdctl`                      |
| `DATABASE_URL`                                  | required                     | Go services, `enricher`              |
| `ARCHIVE_DIR`                                   | `data/archive`               | collector, indexer, media workers    |
| `TIMEZONE`                                      | `America/Montevideo`         | Go services, collector, transcriber, bot |
| `LISTEN_ADDR`                                   | `:8080` (`:8090` for agent)  | control-api, agent                   |
| `CONTROL_API_URL`, `AGENT_URL`                  | `http://localhost:8080/8090` | collector, bot, `hdctl`              |
| `INTERNAL_TOKEN`                                | required                     | control-api, agent, collector, bot, `hdctl` |
| `MCP_TOKEN`                                     | empty: MCP is off            | agent                                |
| `LLM_BASE_URL`, `LLM_API_KEY`, `LLM_MODEL`      | empty: no model              | agent (any OpenAI-compatible server) |
| `LLM2_BASE_URL`, `LLM2_API_KEY`, `LLM2_MODEL`; the same with `LLM3_` | empty       | agent: the cloud models to go on with when the first one fails |
| `LOCAL_LLM_BASE_URL`, `LOCAL_LLM_MODEL`         | empty: no local model        | agent, vision (Ollama and the like)  |
| `TG_API_ID`, `TG_API_HASH`, `TG_SESSION`        | required; `data/telegram.session` | collector                       |
| `BOT_TOKEN`, `OWNER_IDS` (comma-separated)      | required                     | bot                                  |
| `BOT_STATE_DIR`                                 | `data/bot`                   | bot: what is posted already          |
| `GPU_LOCK`                                      | `false`                      | agent, transcriber, vision: take turns on the video card |
| `BACKUP_DIR`, `BACKUP_KEEP`                     | empty: no backups; `14`      | control-api: where the dumps of Postgres go, how many stay |

Tunables. In Docker only the ones marked * are passed on from `deploy/.env`; add the others to `deploy/compose.yaml`
when they are needed.

| Variable                                                                       | Default                                  | Who         |
| ------------------------------------------------------------------------------ | ---------------------------------------- | ----------- |
| `MEDIA_TYPES`*, `MEDIA_MAX_MB`*, `MEDIA_MIN_FREE_GB`*                          | all five types, `20`, `5`                | collector   |
| `TG_PAUSE` (s), `ARCHIVE_PART_MB`, `RECHECK_DAYS`, `RECHECK_HOUR`              | `1`, `20`, `7`, `4`                      | collector   |
| `EMBED_THREADS`*, `EMBED_MODEL`, `EMBED_DEVICE`, `EMBED_MAX_TOKENS`            | `0`: PyTorch decides, `BAAI/bge-m3`, `cpu`, `1024` | enricher |
| `RELEVANCE_DAYS`, `TOPICS_MAX_MESSAGES`                                        | `30`, `10000`                            | enricher    |
| `TRANSCRIBE_MODEL`*, `TRANSCRIBE_DEVICE`, `TRANSCRIBE_COMPUTE_TYPE`*, `TRANSCRIBE_THREADS` | `large-v3-turbo`, `auto`, `auto`, `0` | transcriber |
| `TRANSCRIBE_DAY_MINUTES`*, `TRANSCRIBE_NIGHT`*                                 | `20`, `01:00-07:00`                      | transcriber |
| `OCR_LANGS`, `OCR_TIMEOUT` (s), `VISION_MAX_MB`, `LOCAL_LLM_TIMEOUT` (s)       | `rus+spa+eng`, `60`, `25`, `180`         | vision      |
| `LINKER_WORKERS`, `LINKER_MAX_MB`, `LINKER_TIMEOUT` (s), `LINKER_HOST_INTERVAL` (s) | `3`, `5`, `15`, `2`                 | linker      |

## Events (NATS JetStream)

Every message is one envelope; `id` is also sent as the `Nats-Msg-Id` header.

```json
{ "v": 1, "id": "unique", "type": "msg.ingested", "ts": "2026-12-20T15:04:05Z", "source": "indexer", "payload": {} }
```

`type` equals the subject. Consumers are durable pull consumers named after the service, acknowledge after the
result is saved, and must stand a second delivery. At most 5 deliveries. The streams are created by the Go services;
the Python side waits for them.

| Stream   | Subject                                                                       | Payload                                                                                      | From → to                             |
| -------- | ----------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------- | ------------------------------------- |
| `MSG`    | `msg.ingested`, `msg.edited`, `msg.deleted`, `msg.enriched`                   | `{chat_id, msg_ids[]}`; `enriched`: text of media or a link was added                        | indexer → enricher, analytics         |
| `MEDIA`  | `media.voice`, `media.video_note`, `media.audio`, `media.photo`, `media.document` | `{chat_id, msg_id, type, mime, path, sha256, size, duration, file_name, lang_hint, local_only}`; `path` is relative to the archive | indexer → transcriber, vision |
| `LINK`   | `link.found`                                                                  | `{url_hash, url}`                                                                            | indexer → linker                      |
| `ENRICH` | `enrich.media`                                                                | `{sha256, status, text, description, model, error}`                                          | transcriber, vision → indexer         |
| `ENRICH` | `enrich.link`                                                                 | `{url_hash, status, final_url, title, text, lang, error}`                                    | linker → indexer                      |
| `JOB`    | `job.index.rebuild`                                                           | `{chat_id}`; `null`: every chat                                                              | control-api → indexer                 |
| `JOB`    | `job.analytics.run`                                                           | `{}`                                                                                         | control-api → analytics               |
| `JOB`    | `job.topics.build`                                                            | `{period_from, period_to}`                                                                   | control-api → enricher                |
| `JOB`    | `job.digest.build`                                                            | `{period_from, period_to, target}`                                                           | control-api, agent → agent            |
| `JOB`    | `job.backup.run`                                                              | `{}`                                                                                         | control-api → control-api             |
| `DIGEST` | `digest.draft`, `digest.publish`, `digest.rejected`, `digest.published`       | `{digest_id}`; `draft`: show it to the owner, `publish`: the owner approved, post it          | agent, control-api → bot              |
| `ALERT`  | `evt.alert`                                                                   | `{level, code, text, details{}}`; `level`: `info`, `warning`, `critical`; `text` in Russian  | any → bot                             |

`status` in `enrich.*` is `done`, `failed` or `skipped`. `text` is at most 20 000 characters. `error` is a short fixed
code (`timeout`, `too_large`, `blocked_address`), never a text from outside.

## Plain NATS (not stored)

| Subject                | Kind          | Payload                                                                                                        |
| ---------------------- | ------------- | -------------------------------------------------------------------------------------------------------------- |
| `evt.heartbeat`        | publish, 30 s | Envelope with `{service, started_at, details{}}`                                                               |
| `evt.collector.status` | publish, 10 s and on change | Envelope with `{account: "signed_in"\|"signed_out", paused, chats: [{ref, chat_id, title, username, kind, phase, last_msg_id, problem}]}` |
| `ctl.collector.<cmd>`  | request-reply | Plain JSON. Request: the arguments. Reply: `{ok, error, data}`                                                 |
| `rpc.embed`            | request-reply | Request `{texts[]}`, reply `{model, vectors[][]}` or `{error}`; 1024 numbers, normalised                       |

Collector commands: `reload {}`, `pause {}`, `resume {}`, `recheck {chat_id, days}`, `dialogs {}` → `data: [{chat_id, title, username, kind}]`,
`login.start {phone}`, `login.code {code}`, `login.password {password}` → `data: {step, problem, wait_seconds}` with `step`
`code_sent`, `password_needed`, `signed_in` or `failed`, and `logout {}`.

`phase` is one of the archive's: `recover`, `head_backfill`, `catch_up`, `live`, `paused`, `no_access`.

## The video card

A card of 4 GB holds one model at a time. With `GPU_LOCK` on, whoever is about to use the card (the transcriber, vision
and the agent with the local model) first takes the lock: the key `gpu` in the key-value bucket `locks` of JetStream.
The Go services create the bucket: history 1, `TTL` 60 seconds.

1. Take it with an atomic `create` of the key; the value is `{"owner": "transcriber", "token": "<random>"}`. When the
   key exists, wait 2 seconds and try again.
2. Every 20 seconds renew it: `update` with the last known revision. A holder that died loses it by the `TTL`.
3. **Free the memory of the card**, then `delete` the key with the last known revision. The transcriber moves its model to
   the ordinary memory; vision and the agent ask Ollama to unload: `POST /api/generate` with `{"model", "keep_alive": 0}`
   at the root of `LOCAL_LLM_BASE_URL`, without `/v1`. A server that does not know this request is not an error.

The agent holds the lock for one question or one digest item and gives up after 3 minutes of waiting; the others hold it for
one file, wait as long as it takes, and leave the card alone for 3 seconds after each file: otherwise a queue of files would
never let the agent in. When NATS cannot renew the lock the work in hand goes on.

## The archive

[docs/telegram-archive-format.md](../docs/telegram-archive-format.md), with four optional keys at the end of a `message`:
`views`, `forwards`, `reactions` (`{"total": 14, "top": [["👍", 12]]}`) and `urls` (links hidden behind words).

## HTTP

JSON bodies, `Authorization: Bearer <INTERNAL_TOKEN>`, `X-Actor` (`tg:<id>`, `cli`, `system`). An error is
`{"code": "not_found", "message": "..."}`. A dangerous action needs `"confirm": true` in the body.

### control-api, `:8080`

| Method and path                                  | Body → response                                                            |
| ------------------------------------------------ | -------------------------------------------------------------------------- |
| `GET /healthz`, `GET /readyz`                    | no token                                                                   |
| `GET /v1/status`                                 | → `{version, services[], collector, queues[], messages}`                   |
| `GET /v1/chats`                                  | → `[Chat]`                                                                 |
| `POST /v1/chats`                                 | `{ref, local_only, tags[], lang_hint}` → `Chat`                            |
| `PATCH /v1/chats/{id}`                           | `{enabled?, local_only?, tags?, lang_hint?}` → `Chat`                      |
| `DELETE /v1/chats/{id}`                          | `{confirm, purge}` → `{ok}`; `purge` also removes it from the index        |
| `POST /v1/chats/{id}/recheck`                    | `{days}` → `{ok}`                                                          |
| `POST /v1/collector/pause`, `/resume`            | → `{ok}`                                                                   |
| `POST /v1/telegram/login/start`, `/code`, `/password` | `{phone}`, `{code}`, `{password}` → `{step, problem, wait_seconds}`   |
| `POST /v1/telegram/logout`                       | `{confirm}` → `{ok}`                                                       |
| `GET /v1/telegram/dialogs`                       | → `[{chat_id, title, username, kind}]`                                     |
| `GET /v1/hot?period=week&limit=10`               | → `[HotItem]`                                                              |
| `GET /v1/digests?status=`, `GET /v1/digests/{id}` | → `[Digest]`, `Digest`                                                    |
| `POST /v1/digests`                               | `{period, target}` → `{ok}`; built in the background                       |
| `POST /v1/digests/{id}/publish`, `/reject`       | → `Digest`                                                                 |
| `POST /v1/digests/{id}/items/{n}/remove`         | → `Digest`; `n` counts from 1                                              |
| `PUT /v1/digests/{id}/content`                   | `{title, items[]}` → `Digest`                                              |
| `POST /v1/digests/{id}/feedback`                 | `{item, verdict}` → `{ok}`; `verdict` is `1` or `-1`                       |
| `POST /v1/digests/{id}/published`                | `{message_ids[]}` → `Digest`; the bot reports a finished post              |
| `GET /v1/jobs`, `POST /v1/jobs/{name}/run`       | → `[Job]`, `{ok}`                                                          |
| `PATCH /v1/jobs/{name}`                          | `{cron?, enabled?}` → `Job`                                                |
| `GET /v1/media`                                  | → `[{type, status, count}]`                                                |
| `GET /v1/backups`                                | → `[Backup]`, the newest first; `POST /v1/jobs/backup/run` makes one now   |
| `GET /v1/interests`                              | → `[Interest]`                                                             |
| `PUT /v1/interests/{name}`                       | `{description, positive[], negative[]}` → `Interest`                       |
| `DELETE /v1/interests/{name}`                    | → `{ok}`                                                                   |
| `POST /v1/interests/{name}/examples`             | `{text, positive}` → `Interest`                                            |
| `GET /v1/settings`, `PATCH /v1/settings`         | `{digest_target?, digest_mode?, digest_top_n?, digest_tags?, confirm}` → `Settings` |
| `POST /v1/reindex`                               | `{chat_id?}` → `{ok}`                                                      |
| `POST /v1/audit`                                 | `{action, result, params{}}` → `{ok}`                                      |

```text
Chat     {id, ref, chat_id, title, username, kind, enabled, local_only, lang_hint, tags[], phase, last_msg_id, problem, messages, added_at}
HotItem  {rank, chat_id, chat_title, msg_id, link, title, score, features{msgs, authors, replies, views, forwards, reactions, chats, trend, relevance}}
Digest   {id, period_from, period_to, target, status, title, items[{title, text, links[{title, url}]}], model, created_at, published_ids[]}
Job      {name, cron, enabled, misfire, last_run_at, next_run_at}
Interest {name, description, positive[], negative[]}
Settings {digest_target, digest_mode, digest_top_n, digest_tags[]}
Service  {name, alive, at, started_at, details{}}; `services[]` of the status, `at` is the last heartbeat
Queue    {name, pending, failed}; `queues[]` of the status: media.<type>, link, outbox, events (failed, 7 days)
Backup   {name, size, created_at}
```

`collector` of the status is the payload of `evt.collector.status` and `at`, or `null`. `PATCH /v1/settings` needs
`confirm` to turn `auto` on and to change the channel while it is on. `params` of the audit: numbers, flags and short
Latin words only.

`status` of a digest: `draft`, `approved`, `published`, `rejected`. `digest_mode`: `manual` or `auto`.
`period` is words in Russian, English or Spanish: `week`, `прошлая неделя`, `desde octubre`, `2026-10-01..2026-10-15`.

### agent, `:8090`

| Method and path                                      | Body → response                                                         |
| ---------------------------------------------------- | ----------------------------------------------------------------------- |
| `POST /v1/ask`                                       | `{question, period, chats[]}` → `{answer_id, answer, citations[Hit], model}` |
| `POST /v1/answers/{id}/rating`                       | `{rating}`: `1`, `-1` or `0` → `{ok}`                                   |
| `GET /v1/search?q=&period=&chat=&limit=10&offset=0`  | → `{hits[Hit], more, degraded}`; `degraded`: without vectors            |
| `GET /v1/tools`, `POST /v1/tools/{name}`             | the tools of the model, for trying them by hand                         |
| `POST /mcp`                                          | Model Context Protocol over Streamable HTTP, `Bearer <MCP_TOKEN>`       |

```text
Hit {chat_id, chat_title, msg_id, date, snippet, link, copies, score}
```

An answer refers to its sources as `[1]`, `[2]`: positions in `citations`, from 1.
