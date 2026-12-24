# Overline Agent for Linux

## One-command installation

Open **Infrastructure → Add server**, enter a name, choose **Get install command**, then **Copy command**. Run it on the Linux host with curl and Docker access. The code is private, valid for 15 minutes and consumed once. The installer builds the image from embedded source, claims a reporting token and starts the container. If a code expires or is lost, remove the waiting server and register again.

The installer measures the filesystem containing `~/.overline-disk`. Check `docker logs overline-agent` for the first report. The container restarts unless stopped. Docker administrators can inspect its environment. Removing the server from the dashboard revokes its token.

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

Stop and remove the container with `docker rm -f overline-agent` when decommissioning the server. Docker Desktop reports its Linux VM. Per-container metrics are outside this release.

## Native Linux

With Go 1.23 or newer, run `go -C agent build -o overline-agent .`. Run the binary as an unprivileged user with `OVERLINE_URL` and `OVERLINE_TOKEN` from the configuration in its environment. A systemd service can use `EnvironmentFile=` with the absolute path to the configuration and `ExecStart=` with the absolute path to the binary. The default disk path is `/`. Set `OVERLINE_DISK_PATH` to a directory on a different filesystem if needed.

## Reading the dashboard

The first sample takes about one second. Subsequent reports arrive every 30 seconds. Overline keeps the latest 60 reports per server, up to 20 servers per workspace. The dashboard refreshes every 20 seconds while visible. Waiting means the first report is pending. Offline means more than 90 seconds have passed since the last report, including when the agent loses connectivity. High usage means CPU, RAM or disk usage has reached 90% in the latest report. These badges are private dashboard indicators.

CPU excludes idle and I/O wait. RAM uses total minus available memory. Disk uses filesystem capacity minus free blocks. Network shows combined receive and transmit bytes per second across non-loopback interfaces. Virtual bridges can count the same traffic on multiple interfaces. The network chart scales to the largest sample in the displayed history.
