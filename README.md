# file-transfer-system

The app runs on a Windows, macOS or Linux host. The owner dashboard listens on `127.0.0.1:8080`. The guest explorer defaults to `127.0.0.1:8081` and supports opt-in LAN access. Use separate browser profiles for local testing because cookies are shared across ports within a profile. The app serves its own CSS, JavaScript and QR codes. It runs without Node.js or a CDN.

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

For LAN sharing, stop the local instance first. Run `ipconfig` and use the IPv4 address of the PC's active Wi-Fi adapter, or Ethernet if the PC is wired to the same network as the phone. Replace the example address below.

```powershell
go run . -lan-ip 192.168.1.42
```

Only the guest listener binds to `0.0.0.0:8081`. Open the printed guest page address on the phone, for example `http://192.168.1.42:8081/`. Use the owner's **Copy link** or QR code to join a specific share. Both use the configured IP. The server requires that exact host and port, and POST requests require the matching HTTP origin. If the PC address changes, restart with the new IPv4 address and create a new share.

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

Press **Ctrl+C** in the terminal running `go run .` to stop both servers.
