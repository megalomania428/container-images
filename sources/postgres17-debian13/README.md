<!-- cspell:ignore fusermount initdb PGDATA PGPORT sysusers tzdata zoneinfo GSSAPI llvmjit libstdc psql ctlcluster NoNewPrivileges gconv SASL -->
<!-- markdownlint-disable MD013 -->
# PostgreSQL 17 AppImage

`postgres17-debian13-<IMAGE_VER>.AppImage` from the AppImage releases holds the server and client programs of PostgreSQL 17 from the Debian 13 packages `postgresql-17` and `postgresql-client-17`, together with the libraries they need. The source publishes no container image (`container: false` in `build.yaml`): its image only packs the AppImage. The Debian cluster layer – `pg_wrapper`, `pg_ctlcluster`, `/etc/postgresql` – is not included.

## Host requirements

- glibc 2.41 or newer and `libstdc++`/`libgcc_s` not older than in Debian 13 (GCC 14): these libraries always come from the host, ICU of PostgreSQL needs `libstdc++` even without JIT.
- Time zones come from the host `/usr/share/zoneinfo` (Debian builds PostgreSQL with `--with-system-tzdata`), so the host needs `tzdata`.
- Modules loaded at run time – PAM, Kerberos and SASL plugins, OpenSSL providers, `gconv` – come from the host as well: authentication by PAM, GSSAPI and LDAP with SASL depends on host libraries.
- JIT is cut out: `pg_jit_available()` returns `false`. Setting `params.PG_JIT` to `'1'` in `build.yaml` brings back `llvmjit` and `libLLVM`.

## Programs

The AppImage runs the program named by its symlink name or by the first argument from `usr/lib/postgresql/17/bin`, and `psql` otherwise: `./postgres17-debian13-000.AppImage pg_dump --version`. It sets no `LD_LIBRARY_PATH`, so `archive_command`, `restore_command` and `COPY … PROGRAM` run host programs with host libraries.

## systemd unit

Install the launcher `/usr/local/sbin/postgresql-appimage`, the unit template `postgresql-appimage@.service`, the `sysusers.d` fragment of the `postgres` user and the example `/etc/default/postgresql-appimage.example`, then reload systemd:

```bash
sudo ./postgres17-debian13-000.AppImage install-systemd
```

Without FUSE on the host run the commands below instead: root copies the AppImage into a directory of its own, extracts it there and runs `AppRun` from the extracted tree. `APPIMAGE` names the AppImage file, which `AppRun` started by hand does not get from the runtime:

```bash
APPIMAGE="${PWD}/postgres17-debian13-000.AppImage"
sudo env APPIMAGE="${APPIMAGE}" bash -c '
set -eu
d=""
cleanup() { [ -z "${d}" ] || { cd / && rm -rf -- "${d}"; }; }
trap cleanup EXIT
d="$(mktemp -d /var/cache/postgresql-appimage.XXXXXX)"
cd -- "${d}"
cp -- "${APPIMAGE}" pg.AppImage
chmod 0700 pg.AppImage
./pg.AppImage --appimage-extract >/dev/null
./squashfs-root/AppRun install-systemd
'
```

The directory lies in `/var/cache`, which only root can write to, so no other user can replace it before root runs files from it; `TMPDIR` or `/tmp` could be writable by everyone, and `/tmp` may be mounted without the right to execute. Root runs only its own copy and the tree extracted from it. The directory is removed in every outcome and the exit code of the failed step is kept.

Do not give root `APPIMAGE_EXTRACT_AND_RUN=1` for this: the runtime then extracts into a predictable `/tmp/appimage_extracted_<hash>`, which another user may create beforehand, and leaves the files there. `install-systemd --root <directory>` only writes the files under that directory, without creating the user and reloading systemd.

Each instance is one cluster, for example `17-main`, configured in `/etc/default/postgresql-appimage-17-main`: copy `/etc/default/postgresql-appimage.example` there and edit it, the unit does not start without the file and its `APPIMAGE`:

- `APPIMAGE` – the AppImage to run, readable by `postgres`; required.
- `PGDATA` – the data directory, `/var/lib/postgresql-appimage/17-main` by default.
- `PGPORT` – the port of the instance, `5432` when unset, also part of the socket name in `/run/postgresql`.
  - Only `PGPORT` sets the port: the unit passes it as `-p`, so `port` in `postgresql.conf` and `ALTER SYSTEM SET port` have no effect.
- `INITDB_ARGS` – `initdb` options for an empty `PGDATA`, split on whitespace.
  - `initdb` always gets `--auth-local=peer --auth-host=scram-sha-256` before them, so a cluster without `INITDB_ARGS` has no `trust` in `pg_hba.conf`.
  - `--auth*` options of `INITDB_ARGS` override these defaults.

```bash
sudo systemctl enable --now postgresql-appimage@17-main
sudo -u postgres bash -c 'set -a; . /etc/default/postgresql-appimage-17-main; exec /usr/local/sbin/postgresql-appimage 17-main run psql'
```

The launcher keeps its state under `/var/lib/postgresql-appimage` and works as `postgres` only: run by root it continues as `postgres`, any other user gets an error. Call it as `postgres` or root.

Before each start `init` of the launcher prepares the AppImage as described below and runs `initdb` if `PGDATA` is missing or empty; do not run `init` by hand while the instance runs, it may remove the copy the server runs from. The unit uses `Type=notify` with `postgres` as the main process, `systemctl reload` sends `SIGHUP`, and `systemctl stop` makes a fast shutdown by `SIGINT`.

The unit has `PrivateTmp=yes` in every mode, so `/tmp` of the server is not the `/tmp` of the host, for example with `COPY … TO PROGRAM`.

## FUSE and extraction

Each run of the launcher tries to mount the AppImage through FUSE with `postgres --version`. If that works, the server runs from the mounted AppImage; the unit needs the setuid `fusermount3` of the host, so it sets no `NoNewPrivileges`. The mount lies in the private `/tmp` of the unit and goes away with it: otherwise systemd kills the FUSE process after `postgres` exits and leaves dead `/tmp/.mount_*` mounts.

Otherwise the AppImage is extracted once into `/var/lib/postgresql-appimage/<file name>-<sha256>/` (the file name is cut to 128 bytes) and the server runs from there. Without FUSE every instance has one copy: the server and the programs run through the launcher for this instance use it, while with working FUSE they mount the current AppImage.

Copies no instance points to and leftovers of an interrupted extraction are removed at every start of the unit and at every run of the launcher without FUSE.

Another file under the same name is extracted anew at the next start of the unit, which switches the instance to the new copy and removes the previous one when no other instance uses it; a running server keeps its copy until then.

## Decommissioning

To retire an instance, stop and disable the unit, then delete `/var/lib/postgresql-appimage/instances/<instance>`: its extracted copy, if no other instance uses it, goes away at the next start of the unit or run of the launcher without FUSE. The data directory, `/etc/default/postgresql-appimage-<instance>` and the AppImage stay for the owner to remove.
