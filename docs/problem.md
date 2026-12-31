# Temporary file sharing between a PC and a phone

I want to move large videos between my PC and phone using a browser. The PC hosts the files. From either device, I want to browse the files, upload to the PC and download from it. I manage sharing from a local dashboard on the PC. The phone uses a guest URL and must pair before it can access files. Every deletion requires confirmation.

## Local, LAN and remote sharing

The owner can browse a trusted root and its subfolders, create folders, upload files and export ZIPs. Choosing a folder grants no guest access. After pairing and approval, a guest can browse the selected files or one shared directory. A new link requires a new selection and independent grants for upload, download and delete. The owner must publish a private submission before it appears in the share.

The owner can choose a timed share or explicitly select **No expiry**. The latter removes only the share deadline. Guest codes and confirmations still expire, and revocation or stopping the app ends access.

The owner can use the suggested Guest IP for LAN access or explicitly start a LocalTunnel session through an external public relay. Stopping the tunnel ends remote access through that relay. The guest still needs a code and approval.

## Windows PowerShell trial

From the repository root, run `go run .` with Go 1.25 or later. The guest service uses LAN mode when it detects one suitable address. If detection is ambiguous or unavailable, it stays local. Use `go run . -lan-ip <PC IPv4 address>` to choose the host address manually or `go run . -lan-ip=` for local-only testing. In another PowerShell window, create a temporary folder and open a guest profile for the local trial.

```powershell
$demo = Join-Path $env:TEMP ("explorer-" + [guid]::NewGuid())
$folder = New-Item -ItemType Directory -Path (Join-Path $demo 'files')
Set-Content -LiteralPath (Join-Path $folder.FullName 'video.mp4') -Value 'Synthetic fixture'
Set-Content -LiteralPath (Join-Path $folder.FullName 'sibling.txt') -Value 'Private fixture'
$folder.FullName
$edge = "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe"
& $edge "--user-data-dir=$demo\guest" 'about:blank'
```

In the automatically opened dashboard, open the printed folder. Select only `video.mp4`, create a view-only link and open it in the guest profile or on the phone in LAN mode. Enter the separate guest code, request access and approve it on the owner page. Verify that searching for `sibling` yields no matches. Revoke the link and verify that pairing is required again. The [full walkthrough](../README.md) covers transfers, publication and deletion.

## Proposed acceptance criteria for the finished app

1. **Pairing and access** — Before pairing, the phone can open the guest URL but succeeds in zero attempts to list, upload, download or delete files. After approval, it can browse only the selected files. The guest URL serves zero owner controls in either state.
2. **Large video transfers** — From each device, upload a test video to the PC, have the owner publish guest submissions, find it in the file list and download it. All four transfers must complete, and each stored or downloaded copy must match the original byte for byte.
3. **Deletion confirmation** — With guest deletion off, verify that the guest cannot delete a file. Grant deletion for a new share. On each device, try deleting a file twice. Both attempts must show the exact filename and a permanent-deletion warning. Canceling or dismissing the prompt must leave the file intact. Confirming must remove it from the PC and the file list. A new share starts with guest deletion off again.

4. **Directory deletion** — Test a disposable nested directory as the owner and as an approved guest with Delete permission. Cancel or dismiss the warning and verify every entry remains. Confirm and verify the directory and its contents disappear. Check that the explorer and shared roots remain protected and file-only guests cannot delete any directory.

## Missing baseline measurements

The typical and largest video sizes are unknown. There are no measured upload or download times or transfer rates for either device. A representative video size and timing targets remain open, so the transfer check measures completion and integrity.
