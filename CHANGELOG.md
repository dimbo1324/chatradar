# Changelog

The section below is about the earlier implementation, removed on 2026-12-22.

## [0.1.0] - 2026-12-21

- The collector, indexer, transcriber, analytics, agent and control API over the Telegram
  archive; the bot, the enricher, vision and the linker.
- Backups in zip volumes of at most 4 GB, a monthly restore drill, storage watch and cleanup
  from the bot.
- The morning and weekly reports, answer ratings, the spending guard, prompt presets.
- Memory limits for every container and a light machine profile.
- One `[retention]` section of `server.toml` and a daily retention job.
- The server's version in `/status`, `hdctl status` and the logs, and this file.
