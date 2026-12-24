# Down Bad agent

Choose **Infrastructure → Add server** on the dashboard. Select the operating system of the machine being monitored, even if you use a different machine to open the dashboard. The command includes a private, one-use code valid for 15 minutes. Never share it or post it in a ticket.

## Windows and macOS

Use Windows PowerShell 5.1 or newer on x64 or ARM64, or Terminal on Intel or Apple silicon. Run as your regular user. The command fetches the corresponding executable from GitHub Releases and verifies its SHA-256 digest before running it. These builds have no publisher certificate. Respect operating system and organization restrictions on unsigned software.

The agent runs in your login session, starts at sign-in and reports every 30 seconds. It measures the volume holding the agent directory. Sleeping or signing out stops reports. No Go, WSL or container runtime is needed for host metrics. For Docker inventory, select Docker during setup and make the Docker CLI and daemon available to the same user. Private checks use the same local target restrictions as Linux.

| Platform | Installation folder | Login item |
| --- | --- | --- |
| Windows | `%LOCALAPPDATA%\DownBadAgent` | Down Bad Agent in Startup |
| macOS | `~/Library/Application Support/DownBadAgent` | `~/Library/LaunchAgents/dev.shadylabs.downbad.plist` |

Keep `agent.json` private. It holds the reporting credential. Edit the adjacent `checks` file for local checks. If enrollment succeeded but startup failed, run the installed executable with `start`. To stop reporting, remove the login item and discard local credentials, run the matching command below.

Windows PowerShell

```powershell
& "$env:LOCALAPPDATA\DownBadAgent\downbad-agent.exe" uninstall
```

Mac Terminal

```sh
"$HOME/Library/Application Support/DownBadAgent/downbad-agent" uninstall
```

After exit, delete the installation folder. Remove the server from Infrastructure to revoke the credential and erase its stored history.

## Building desktop releases

Use Go 1.25.12 and `sh scripts/build-desktop-agents.sh /tmp/downbad-release` from the repository root with a fresh output path. Publish only the four desktop artifacts and SHA256SUMS under a new version tag. Pin the tag and checksums in the frontend installation module before releasing its UI. Never replace assets for an existing tag.

## Linux one-command installation

Open **Infrastructure → Add server**, enter a name, choose **Get install command**, then **Copy command**. Run it on the Linux host with curl and Docker access. The code is private, valid for 15 minutes and consumed once. The installer builds the image from embedded source, claims a reporting token and starts the container. If a code expires or is lost, remove the waiting server and register again.

The installer measures the filesystem containing `~/.overline-disk`. Check `docker logs overline-agent` for the first report. The container restarts unless stopped. Docker administrators can inspect its environment. Removing the server from the dashboard revokes its token.

## Docker discovery and private checks

The new installer mounts `~/.overline/services` read-only at `/overline`. Keep the parent directory private and its services directory traversable by UID 65534. With Docker monitoring selected, the installer snapshots container names, state and status using the host Docker CLI. It adds a user cron entry marked `# overline-docker` to refresh the snapshot every minute. Enable cron and ensure its PATH includes Docker. The agent sees up to 50 containers. Delete the marked entry with `crontab -e` when retiring the agent.

The agent rereads `/overline/checks` every 30 seconds. For native operation put this file at that path. For Docker edit `~/.overline/services/checks` on the host and make the file readable by UID 65534. List up to eight distinct names and local URLs, one pair per line.

```text
api http://127.0.0.1:8080/health
database tcp://192.168.1.20:5432
```

Use only services you administer. The installer command contains reversible base64 targets. Never include credentials. The agent rejects public addresses, arbitrary hostnames, query strings and user info. It does not follow redirects. HTTP 2xx and 3xx pass. TCP only tests connection. Checks time out after four seconds. Only labels, protocol, results, HTTP status and latency are reported.

## Manual installation from source

For manual setup, use the workspace API to POST a name to `/v1/servers` without the install flag. Save the returned token as `OVERLINE_TOKEN` and the dashboard origin as `OVERLINE_URL` on that Linux host in a private file called `overline.env`. Set permissions to 600. Each token can send reports for one server. To revoke it and erase the history, remove the server in Overline. Register again if you lose the token.

Set `OVERLINE_URL` to the reachable HTTPS origin of your deployment. HTTP is supported on loopback for local testing only. The URL copied from a localhost dashboard points to the machine running the agent. The agent opens outbound connections and requires no inbound port.

## Docker on Linux

Run these commands from the directory containing `agent/` and `overline.env`. Host networking provides the Linux host’s network counters. The empty read-only directory selects the filesystem to measure. Put it on the volume you want to monitor.

```sh
chmod 600 overline.env
mkdir -p .overline-disk
docker build -t overline-agent ./agent
docker run -d --name overline-agent --restart unless-stopped \
  --network host --read-only --cap-drop ALL --env-file overline.env \
  -e OVERLINE_DISK_PATH=/disk -v "$PWD/.overline-disk:/disk:ro" overline-agent
```

Stop and remove the container with `docker rm -f overline-agent` when decommissioning the server. Docker Desktop reports its Linux VM. For optional service monitoring add a read-only bind mount from the snapshot directory to `/overline`. Container state and health are available. CPU and memory are host-level.

## Native Linux

With Go 1.25 or newer, run `go -C agent build -o overline-agent .`. Run the binary as an unprivileged user with `OVERLINE_URL` and `OVERLINE_TOKEN` from the configuration in its environment. A systemd service can use `EnvironmentFile=` with the absolute path to the configuration and `ExecStart=` with the absolute path to the binary. The default disk path is `/`. Set `OVERLINE_DISK_PATH` to a directory on a different filesystem if needed.

## Reading the dashboard

The first sample takes about one second. Subsequent reports arrive every 30 seconds. Overline keeps the latest 60 reports per server, up to 20 servers per workspace. The dashboard refreshes every 20 seconds while visible. Waiting means the first report is pending. Offline means more than 90 seconds have passed since the last report, including when the agent loses connectivity. High usage means CPU, RAM or disk usage has reached 90% in the latest report. Infrastructure alerts are opt-in. In Alerts, choose All servers to send webhook updates when problems change and an all-clear on recovery.

CPU excludes idle and I/O wait. RAM uses total minus available memory. Disk uses filesystem capacity minus free blocks. Network shows combined receive and transmit bytes per second across non-loopback interfaces. Virtual bridges can count the same traffic on multiple interfaces. The network chart scales to the largest sample in the displayed history.
