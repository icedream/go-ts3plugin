# Real TeamSpeak client integration test

This command runs `display-url-titles` in the real TeamSpeak 3.6.2 client under Xvfb. It uses a disposable TeamSpeak server, a fresh client profile, and a loopback HTTP server. The test checks a real text-message callback and the resulting HTTP request. It does not check visible title rendering.

## Requirements

- Linux with `/proc` and a C compiler for cgo.
- Go at the version declared by `go.mod`.
- TeamSpeak 3.6.2 client and API 26 SDK headers.
- `Xvfb`, `xdotool`, and `xwininfo`.
- ImageMagick `import` for failure screenshots.
- A TeamSpeak server directory or its `tar.bz2` archive.

The client launcher defaults to `/opt/teamspeak3/ts3client_runscript.sh`. Override it with `-client` when needed. SDK include paths can be supplied through `CGO_CPPFLAGS` as described in the repository README.

## Run

From the repository root, set `EXPECTED_SHA256` to the archive's 64-character hexadecimal digest:

```sh
go run ./cmd/ts3-integration \
  -server-archive=/path/to/teamspeak3-server_linux_amd64.tar.bz2 \
  -server-sha256="$EXPECTED_SHA256" \
  -runs=3
```

The SHA256 flag takes the expected hexadecimal digest, not a path. To use an already extracted server instead:

```sh
go run ./cmd/ts3-integration -server-dir=/path/to/teamspeak3-server_linux_amd64
```

Use `-profile-template=/path/to/bootstrapped/.ts3client` to skip first-run setup. Without it, the command creates and bootstraps a fresh profile. Use `-keep` to retain successful artifacts. Failures print the artifact directory after process cleanup.

The command performs a negative control with the untagged plugin, then runs the tagged callback scenario. Three fresh runs are the default. Unit tests for the helper code can be run separately:

```sh
go test ./cmd/ts3-integration -v
```

## Isolation and cleanup

The harness creates temporary home, XDG, runtime, temporary, working, server, and artifact directories. It removes proxy, D-Bus, PulseAudio, display, and Wayland variables from test processes. It never intentionally uses an existing TeamSpeak profile.

First-run setup uses `xdotool` in the disposable profile, including license acceptance. The bootstrap client can download ClientQuery. The harness then stops that client, removes ClientQuery files and `addons.ini`, and restarts the test client. The test client loads only `display-url-titles.so`.

The tagged plugin connects with `guiConnect` after receiving `/ts3gotest connect`. It does not call `StartConnection` during initialization. ServerQuery discovers the test client's `clid` and sends the URL message. The HTTP request and correlated log markers are the assertions; GUI actions are setup only.

Every owned process starts in its own process group. Cleanup sends TERM, then KILL if needed, and waits for the owned processes. Pre-existing TeamSpeak client PID and start-time identities are checked before and after the run. Failure artifacts are preserved after cleanup. A host crash or SIGKILL can still leave processes behind.

## Limits

The test requires a GUI client and Linux process management. It does not provide a mock `TS3Functions` unit harness, test TeamSpeak 5, or assert visible title rendering. Server credentials are read only from the disposable server log and are not written to Git.
