# gomoku-practice

A self-contained web app for practicing Gomoku on a 15x15 board, with a shape library for saving positions and a game recorder with replay controls.

## Features

- 15x15 SVG board rendered in the browser, click to place or remove stones
- Three play modes: alternating colors, single color, and record (appends ordered moves)
- Shape library: save arbitrary board positions by name and load them back
- Game library: save recorded move sequences and step through them with first/prev/next/last controls
- SQLite storage at `$HOME/.local/share/gomoku-practice/gomoku.db` with automatic schema migration on startup
- Single static binary: Go server with embedded static assets and embedded migration files

## Installation

Requires Go 1.25 or newer.

```sh
go install gomoku-practice@latest
```

Or build from source:

```sh
git clone https://github.com/hegner123/gomoku-practice.git
cd gomoku-practice
go build -o gomoku-practice .
```

## Usage

Start the server on the default port (`:8080`):

```sh
./gomoku-practice
```

Then open http://localhost:8080 in a browser.

Flags:

```
-addr string      listen address (default ":8080")
-db string        sqlite db path (default: $HOME/.local/share/gomoku-practice/gomoku.db)
-migrate string   run migration command (up|down|status|reset|version) and exit
```

Examples:

```sh
./gomoku-practice -addr :9000
./gomoku-practice -db ./gomoku.db
./gomoku-practice -migrate status
```

## API

All endpoints accept and return JSON.

| Method | Path | Purpose |
|--------|------|---------|
| GET | `/health` | Liveness check with DB ping |
| POST | `/api/shapes` | Create a named shape from a list of stones |
| GET | `/api/shapes` | List saved shapes |
| GET | `/api/shapes/{id}` | Fetch a shape with its stones |
| DELETE | `/api/shapes/{id}` | Remove a shape |
| POST | `/api/games` | Create a new recorded game |
| GET | `/api/games` | List saved games |
| GET | `/api/games/{id}` | Fetch a game with its moves |
| DELETE | `/api/games/{id}` | Remove a game and its moves |
| POST | `/api/games/{id}/moves` | Append a move `{row, col, color}` |
| DELETE | `/api/games/{id}/moves/last` | Undo the last move |

## License

Released under the [MIT License](LICENSE).
