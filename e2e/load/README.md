# Measure a server under load

Run from the repository root, after `make build` and `vp install` in `e2e`. Each script starts
the server it is given on a free port, with a temporary home and the mock runner. No browser is
needed.

## Load

`make load` builds the server and runs this script on it.

```sh
node e2e/load/load.mjs target/go/calin > load.json
```

The script starts ten tasks together and waits for each agent's first text delta.
The mock holds those turns open. The script queues 64 messages of 128 KiB each on
one task. It checks every sequence number on five full WebSocket replays.

JSON times are in milliseconds. Each read has 200 samples. The list and session
page measure the sessions and session detail APIs. The script also measures the
conversation of a short task and the HTML page. Replay includes opening the socket
and ends at the subscription acknowledgement. Memory samples use the server
process's resident set from `ps`. On Linux, `processor_ms` is the server's processor
time for one message, one read and one replay of a task with 60 short messages. A sampled
peak can miss short spikes. Repeat on the same idle machine when comparing builds.

## Long runs

```sh
node e2e/load/soak.mjs target/go/calin 480 > soak.jsonl
```

For the given minutes, ten workers start tasks, send messages, read pages, open sockets and
terminals, and archive. Each line gives the server's processor time, resident memory, threads, open
files and child processes. A number that keeps growing after the first hour is a leak. An error is
counted and the worker goes on with a new task. Needs Linux.
