default:
    @just --list

build:
    go build -o gomoku-practice .
    codesign -s - gomoku-practice

test:
    go test ./...

run: build
    ./gomoku-practice

install: build
    go install .

sqlc:
    sqlc generate

migrate-status: build
    ./gomoku-practice -migrate status

clean:
    rm -f gomoku-practice debug.log
