# kodo

Uptime monitor, incident alerting, and public status page backend written in Go.

## Stack

- **Language:** Go (`net/http` stdlib `http.ServeMux`)
- **Database:** PostgreSQL (`pgx/v5`, `goose`)
- **Cache / Rate Limiting / PubSub:** Redis (`go-redis/v9`)

## Status

Work in progress — see [DESIGN.md](./DESIGN.md) for architecture, data model, and build phases.
