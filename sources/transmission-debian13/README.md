<!-- cspell:ignore journalctl msmtp msmtpq msmtprc transmail starttls certcheck -->
<!-- cspell:ignore cidfile quadlet trixie -->
<!-- markdownlint-disable MD013 -->
# Transmission 4.1.4 on Debian 13

`transmission-cli`, `transmission-common` and `transmission-daemon` 4.1.4 together with `msmtp` 1.8.28 are rebuilt in a builder stage from the Debian trixie packaging with the patches from `patches/`; the final `debian:trixie-slim` stage receives only the resulting `.deb` files.

The `pre` job runs the Transmission and msmtp suites on the compiled trees. The final image build skips both suites.

```bash
GANTRY_SOURCES=transmission-debian13 GANTRY_TARGET=pre gantry build
```

The `pre` stage fails unless each suite reports a passed test. In parallel, `pre-stage-fixtures` uses Podman on the runner to check this rule with fixtures instead of building the pinned sources. Gantry does not prepare an upstream checkout for that job.

```bash
GANTRY_SOURCE=transmission-debian13 GANTRY_TARGET=pre-stage-fixtures gantry test
```

A finished torrent sends mail through `/usr/local/bin/transmail.sh` → `mutt` → `/usr/bin/msmtpq` → `msmtp`.

The `msmtpq` queue lives in the named volume `transmission-msmtpq` mounted to `/var/spool/msmtpq`, so queued mail survives a service restart and `--rm` (only anonymous volumes are removed with a container).

## Podman Quadlet

`/etc/containers/systemd/transmission.container`:

```ini
[Unit]
Description=transmission
Wants=network-online.target
After=network-online.target

[Container]
Image=ghcr.io/megalomania428/transmission-debian13:latest
EnvironmentFile=/etc/default/transmission
ContainerName=transmission
HostName=transmission
RunInit=true
# Network=host of thru publish ports:
PublishPort=9091:9091
PublishPort=11000-11110:11000-11110/tcp
PublishPort=11000-11110:11000-11110/udp
Volume=/home/torrent/.config/transmission:/etc/transmission-daemon
Volume=/home/lib/t:/home/lib/t
Volume=transmission-msmtpq:/var/spool/msmtpq:U
PodmanArgs=--cidfile=%t/user/921/%N.cid --runtime runc
UserNS=keep-id

[Service]
User=torrent
Group=torrent
RestartSec=1
Restart=always
StartLimitInterval=0
SyslogIdentifier=transmission
TimeoutStopSec=22s
TimeoutStartSec=11m
```

`PodmanArgs` moves the container ID file to `%t/user/888/%N.cid` (`888` is the UID of `podman`, `%t` of the system manager is `/run`), so the extra `ExecStop` and `ExecStopPost` remove the container through that file; they run before the Quadlet generated ones, which then find no file and do nothing.

## Environment

`/etc/default/transmission`:

```bash
TRANSMAIL_FROM=transmission@example.org
TRANSMAIL_TO=admin@example.org
MSMTPQ_PERIOD=555
TRANSMISSION_RPC_PASSWORD=
```

Without `TRANSMAIL_FROM` or `TRANSMAIL_TO` no mail is sent; `TRANSMAIL_FROM` may include a display name, for example `Transmission <transmission@example.org>`, and is passed to `mutt` as `EMAIL`; `MSMTPQ_PERIOD=0` turns the background queue flush off; `TRANSMISSION_RPC_PASSWORD` is read only when `settings.json` does not exist yet, and when it is empty or missing a random password is printed to the container log (`journalctl -t transmission`); a value that starts with `{` and is at least 41 characters long is treated by Transmission as an already salted hash, the same as in `settings.json`.

## Config directory

The host directory `/home/podman/.config/transmission` is mounted to `/etc/transmission-daemon` and holds `settings.json` (when it is missing it is created from the image default with the RPC password from `TRANSMISSION_RPC_PASSWORD` or a random one, and the daemon rewrites the file on start), the daemon state (`torrents/`, `resume/`, `stats.json`) and `msmtprc` (without it the queue flush does not start); `/home/lib/t` holds the downloads (`download_dir` is `/home/lib/t/files`).

```config
# msmtp relay config
account default
host relay host
auth on
user relay-user@domain.com
password relay-password
port 25
tls on
tls_starttls on
tls_certcheck off
from "transmission <relay-user@domain.com>"
allow_from_override on
set_from_header on
syslog LOG_MAIL
```
