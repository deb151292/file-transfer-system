# File-transfer-system

Use this app to move large files, such as videos, between your PC and phone without uploading them to cloud storage. Guests use a browser. You choose which files or folder to share, approve each guest and control whether they can upload, download or delete files. You can revoke access at any time.

**LAN downloads** can be very fast on a good local network because files travel directly from the host PC to the receiving device. **Remote downloads** use LocalTunnel and depend on both internet connections, especially the host PC’s upload speed and the receiving device’s download speed.

**Platform testing** — The app has been tested on Windows. The macOS and Linux builds compiled successfully, but the app has yet to be tested on either platform. Any platform-specific bugs remain unverified and unresolved.

The owner dashboard listens on `127.0.0.1:8080`. The guest explorer uses port 8081 and automatically enables LAN access when the host has one suitable LAN IPv4 address. Use separate browser profiles for local testing. The app serves its own CSS, JavaScript and QR codes. Local and LAN sharing run without Node.js or a CDN.

## Explorer and access

- Starting the app opens the owner dashboard in the default browser and signs it in automatically. Use that browser profile for the dashboard. Choose a Windows drive or enter an absolute folder path and select **Open Directory**. Opening it grants no guest access. Use **Back to drive selection** on Windows or **Back to folder selection** on macOS and Linux.
- Share individual regular files or one directory. The default deadline is 60 minutes, adjustable from 1 to 1440. Check **No expiry** to keep the share valid until revoked or otherwise invalidated. The link and QR code identify the share. Send the separate guest code using **Copy code**. Each new browser session must enter the code and receive owner approval, even on the host PC. The code still lasts up to five minutes. Five wrong attempts pause entry for one minute. Existing approved sessions continue until the share expires or is revoked.
- File shares show a flat list. Directory shares let guests browse only the selected directory and its descendants. The server checks the session, share, grant and file identity for every operation. Guests cannot create folders.
- Owners and guests with Download permission can select two or more directories and use **Download selected (N)** to stream one ZIP. Each directory has its own top-level folder. The archive skips duplicate descendants, symlinks and incomplete uploads.
- View includes metadata and previews for supported images, audio, video and text up to 1 MiB. Unsupported formats show a fallback. **Anything delivered to a browser for preview can be saved**, even when Download is off. Download separately enables the original-file download action.
- Upload, Download and Delete start off. Guest uploads enter a private inbox under the selected root. Only the owner can use **Add to share** to publish a submission at the root. Existing files are protected from overwrites. Use a filesystem with hard link support, such as NTFS, APFS or ext4. Unpublished submissions remain on disk in the hidden-from-explorer inbox after revocation.
- The owner can delete files and subdirectories inside the explorer root. Guests with Delete permission can delete shared files and, for directory shares, subdirectories and their contents. Explorer, drive and shared roots are protected. Confirm each permanent deletion within 30 seconds. Cancel or Escape preserves the contents. Trees containing links, partial uploads or active transfers are refused. If removal stops partway, the explorer reports the failure and refreshes.
- **Revoke** ends access and interrupts active transfers. Shares survive browser reloads and are held in memory only. Stopping the app invalidates every share, including those with **No expiry**.

## Run locally on macOS or Linux

Install Go 1.25 or later and use a graphical desktop with a default browser. The dashboard launcher uses `open` on macOS and `xdg-open` on Linux. From the repository root, run the whole package.

```sh
go version
go run .
```

In a second terminal, create a disposable folder and print its absolute path.

```sh
demo=$(mktemp -d)
mkdir "$demo/Example folder"
printf 'Synthetic fixture\n' > "$demo/Example folder/sample.txt"
printf '%s\n' "$demo"
```

Paste the printed path into **Folder path** and select **Open Directory**. Open **Example folder** and share only the sample file. Use a separate browser profile for the guest, enter the guest code and approve the request in the dashboard. For LAN mode, use `go run . -lan-ip 192.168.1.42` with the host's actual IPv4 address.

## Run locally in Windows PowerShell

Install Go 1.25 or later and open PowerShell in the repository root. Run the entire package with `go run .` so Go includes the session, file and UI code. Running `go run main.go` alone produces `undefined: newSystem`.

```powershell
go version
go run .
```

To override detection, stop the running instance and replace the example with the host's **Guest IP**.

```powershell
go run . -lan-ip 192.168.1.42
```

Only the guest listener binds to `0.0.0.0:8081`. Use the owner's **Copy link** or QR code to join a specific share. Both use the configured IP. The server requires that exact host and port, and POST requests require the matching HTTP origin.

Keep the app running. In a second PowerShell window, create a fresh sample folder and a temporary guest profile. Keep the upload and download fixtures outside the shared folder.

```powershell
$demo = Join-Path $env:TEMP ("transfer-" + [guid]::NewGuid())
$share = New-Item -ItemType Directory -Path (Join-Path $demo 'share')
$copies = New-Item -ItemType Directory -Path (Join-Path $demo 'copies')
Set-Content -LiteralPath (Join-Path $share.FullName 'owner sample.txt') -Value 'Owner fixture'
Set-Content -LiteralPath (Join-Path $share.FullName 'guest sample.txt') -Value 'Guest fixture'
Set-Content -LiteralPath (Join-Path $demo 'upload.txt') -Value 'Upload fixture'
$nested = New-Item -ItemType Directory -Path (Join-Path $share.FullName 'clips')
Set-Content -LiteralPath (Join-Path $nested.FullName 'video.mp4') -Value 'Synthetic bytes for transfer testing'
Set-Content -LiteralPath (Join-Path $nested.FullName 'sibling.txt') -Value 'Private fixture'
$share.FullName
$copies.FullName
$edge = "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe"
& $edge "--user-data-dir=$demo\guest-profile" 'about:blank'
```

1. In the automatically opened owner dashboard, paste the printed sample folder path and select **Open Directory**. Use **+ Folder** to create a test folder. Select both folders and use **Download selected (2)** to save one ZIP in the copies directory. Open **clips** and try **Back**, **Up** and the breadcrumbs.
2. Select only `video.mp4` and choose **Share selected**. Verify the file list and expiry. Leave the three optional switches off and select **Create link**. Use **Copy link** to open the invitation in the guest profile. The QR code contains the same link.
3. Use **Copy code** on the owner page. Paste the code into the guest profile and select **Request access**. Verify the guest waits for approval. Review the files and grants on the owner page and approve the request. Only `video.mp4` should appear. The synthetic bytes are a transfer fixture, so the video player should show a preview error. Try searching for `sibling` and switch themes.
4. Revoke the share. Create another link for the same file with **Upload**, **Download** and **Delete** enabled, then pair and approve again. Upload the demo's `upload.txt` from the guest page. Check progress and verify that the guest list still contains only the video. Select **Add to share** on the owner page and refresh the guest list. Open the text preview.
5. Set the guest profile's download location to the printed copies folder and download `upload.txt`. Compare the hashes of the original, published and downloaded copies.

   ```powershell
   Get-FileHash -LiteralPath @(
       (Join-Path $demo 'upload.txt')
       (Join-Path $share.FullName 'upload.txt')
       (Join-Path $copies.FullName 'upload.txt')
   )
   ```

6. On the owner page try deleting `owner sample.txt`. On the guest page use `upload.txt`. Verify the exact name and warning. Select **Cancel**, then reopen the prompt and press **Esc**. Both files should remain. Confirm each deletion and check that the list refreshes.
7. Select **Revoke** and verify that the guest returns to pairing. Use **Share** on the **clips** directory, enable Download and repeat the code and approval steps. Verify that the guest can browse its contents but cannot navigate to the parent. Revoke the share and close the temporary guest profile.
8. For a directory test, create a disposable subdirectory inside **clips** and upload a sample file into it. In the share dialog set 15 minutes, check **No expiry** and verify that the minutes field is disabled. Uncheck it to restore 15, then check it again and grant **Delete**. Pair and approve in a guest profile. Reload both pages and check the share summary. On the guest page, select **Delete** on the disposable directory. Verify the name and contents warning, cancel, then repeat and confirm. Verify the shared root remains and revoke the share.

## Guest IP and two-device checks

On all three platforms, `go run .` checks active network interfaces for private IPv4 addresses. With one suitable address, the guest listener accepts connections on all IPv4 interfaces and the guest URL uses that address. Startup prints the mode, owner URL and guest base URL. The owner dashboard stays at `http://127.0.0.1:8080/`. For a host at the example address, the guest base is `http://192.168.1.42:8081/`.

With no suitable address or several candidates, the app explains the fallback and uses `http://127.0.0.1:8081/` for local testing. Use `go run . -lan-ip <device-ip>` with the host address on the phone's network to override detection. Use `go run . -lan-ip=` to request local-only mode explicitly. Automatic LAN startup never starts LocalTunnel.

**Refresh IP** repeats discovery. In LAN mode, select or enter an assigned host address and use **Apply LAN IP** to update existing links, QR codes and validation. Use the updated link on the phone.

1. On Windows, follow the PowerShell sample setup above. On macOS or Linux, use the shell sample setup. Connect the phone to the same network as the host.
2. Run `go run .` and check for LAN mode. If the app falls back to local mode, restart with the explicit address above. Open the disposable folder and create a view-only share.
3. On the phone, open the LAN link or scan its QR code. Enter the separate guest code and wait for owner approval. Check that only the selected file appears. Revoke the share and verify that the phone returns to pairing.

## Optional LocalTunnel remote sharing

LocalTunnel uses an external public relay. Starting it makes the guest service publicly reachable. Guest codes, approval and share permissions still apply. Local and LAN use require only Go. For remote mode, install Node.js 22 or later and npm, then run these commands from the project root in PowerShell or a macOS/Linux shell.

```sh
cd tunnel
npm ci --ignore-scripts
npm test
cd ..
go run .
```

Run the app from the repository root or keep the installed `tunnel` directory beside the executable. The app launches the installed helper only when the owner selects **Start tunnel**. It forwards only to the loopback guest service. No package installation happens at startup.

1. Select **Start tunnel** and wait for **running**. The panel shows the assigned HTTPS address and a **Copy** action. Each active share has a separate **Copy remote link** and **Remote QR code**.
2. On the second device, use the remote link or QR code and enter the separate guest code. Approve the request on the host. Verify the selected file is visible and the dashboard is inaccessible.
3. Select **Stop tunnel**. Check that the remote address and QR controls disappear and the remote link stops working. Local and LAN shares retain their settings. Restarting the tunnel requires another click and may assign a different address.

## Run the checks

Run these commands from the repository root in PowerShell or a macOS/Linux shell. The race detector requires cgo and a compatible C compiler on a supported target.

```powershell
go test ./...
go vet ./...
go test -race ./...
```

Build a native executable outside the repository using the command for your host.

```powershell
go build -o (Join-Path $env:TEMP 'file-transfer.exe') .
```

```sh
go build -o "${TMPDIR:-/tmp}/file-transfer" .
```

## Stop the app

The signed-in owner dashboard sends a heartbeat on load and every 3 seconds,
including while the explorer is open. Monitoring starts with the first valid
heartbeat. Any signed-in owner tab keeps the app running. After 15 seconds
without an owner heartbeat, the app shuts down. Guest activity does not
extend the deadline.

Browsers can delay or suspend timers in background tabs, and a sleeping
device can interrupt heartbeats. The app may stop even with a tab open.
Returning to a visible page or restoring it from browser history sends
another heartbeat if the app is still running.

Automatic shutdown and **Ctrl+C** both end shares, cancel active transfers,
stop both servers and wait for the managed tunnel helper to exit.

To check this locally, run `go run . -lan-ip=` and use the temporary sample
folder from the walkthrough.

1. Refresh the signed-in dashboard and reopen the explorer. Wait more than
   15 seconds and verify that the page still works.
2. Open the dashboard in a second tab in the same browser profile. Close
   the first tab and verify that the second still works after 15 seconds.
3. Close the last owner tab. After about 15 seconds from the last heartbeat,
   check that the process exits and the old guest page cannot reconnect.
4. Run `go run . -lan-ip=` again. Verify that the new dashboard opens and
   the old shares are gone.
