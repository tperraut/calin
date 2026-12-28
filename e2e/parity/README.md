# Compare two Calin servers

Run from the repository root. Both targets default to the Rust
release binary. Supply paths to test other builds.

```sh
make parity BINARY_A=target/release/calin BINARY_B=/path/to/other/calin
make load BINARY=target/release/calin > load.json
```

`make parity` installs the existing e2e dependencies and builds the loopback sign-in
provider. It runs the comparison tests, including a proxy that changes five parts of
the reference server's replies. After setup you can run the scripts directly.

```sh
node e2e/parity/parity.mjs target/release/calin /path/to/other/calin
node e2e/parity/load.mjs target/release/calin
```

Each server runs with a temporary home and the mock runner. Private mode needs IPv6
loopback. No browser is required. The terminal runs a fixed test program so shell
prompts and input echo cannot change the sequence of binary frames.

## Reading a difference

The command exits with a failure if a scenario fails, a reply differs or a route
lacks a dedicated scenario. Each difference names the mode, request number, method,
path and field. Arrays and socket messages retain their order. Header names are
case insensitive. Repeated values keep their order. The WebSocket client validates
the handshake against its random key.

The comparison assigns names to generated IDs and reuses them in references.
It accounts for temporary paths, ports, Git commits, credentials, clocks and the
length of variable durations. It compares the shape of the memory reply and
measures actual resident memory in the load test.

`routes.mjs` reads the Rust route table and the three sign-in routes. Every route
gets eight probes in each mode, plus its scenario in `scenarios.mjs`. Some routes
ignore unknown query parameters, and some modes refuse an operation by design.
The mock keeps the agent token private. Direct MCP requests check refusals.
The question and dispatch scenarios exercise successful calls through the mock.
Polling waits for state changes. The test compares the resulting snapshots.

## Load measurements

The script starts ten tasks together and waits for each agent's first text delta.
The mock holds those turns open. The script queues 64 messages of 128 KiB each on
one task. It checks every sequence number on five full WebSocket replays.

JSON times are in milliseconds. Each read has 200 samples. The list and session
page measure the sessions and session detail APIs. The script also measures the
conversation of a short task and the HTML page. Replay includes opening the socket
and ends at the subscription acknowledgement. Memory samples use the server
process's resident set from `ps`. On Linux, `processor_ms` is the server's processor
time for one message, one read and one replay of a task with 60 short messages. A sampled peak can miss short spikes. Repeat on
the same idle machine when comparing builds.

## Long runs

```sh
node e2e/parity/soak.mjs target/release/calin 480 > soak.jsonl
```

For the given minutes, ten workers start tasks, send messages, read pages, open sockets and
terminals, and archive. Each line gives the server's processor time, resident memory, threads, open files and
child processes. A number that keeps growing after the first hour is a leak. An error is counted
and the worker goes on with a new task. Needs Linux.
