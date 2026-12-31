# Codex instructions for the temporary file-sharing app

## Scope

Support Windows, macOS and Linux hosts using Go 1.25 or later, bundled browser assets, and a small Node.js LocalTunnel helper. Keep the app usable locally without Node.js. Use synthetic files in temporary directories for all tests.

## Boundaries

- Keep the owner dashboard on `127.0.0.1:8080` and use separate routers. Bind the guest to `0.0.0.0:8081` for one unambiguous detected LAN IPv4 address or an explicit valid `-lan-ip`. Use `127.0.0.1:8081` for local-only mode, including `-lan-ip=` and ambiguous or unavailable discovery. Use the selected guest address in links and QR codes. Enforce exact Host checks and require the matching Origin for POST requests.
- Only tunnel the guest listener at 127.0.0.1:8081. Start LocalTunnel only after an authenticated owner explicitly selects Start tunnel. Accept only the active tunnel origin for forwarded state changes. Clear remote links and stop the owned helper on shutdown. Use a fake tunnel for automated tests. Ask before starting a real tunnel during development.
- Send an authenticated, same-origin owner heartbeat on load and every 3 seconds. Start the shared 15-second deadline on the first valid heartbeat. Only owner heartbeats extend it. Use the same bounded cleanup for timeout and Ctrl+C, cancel transfers and wait for the tunnel helper. Test deadlines with a virtual clock.
- Use a one-time owner sign-in code. Only the authenticated owner may select a trusted root, create folders, manage shares or publish guest uploads. Opening a root grants no guest access.
- Require a separate guest code and explicit owner approval for each guest session. Keep the code out of links, QR codes and logs. It expires after five minutes. Pause entry for one minute after five wrong attempts.
- Share only explicitly selected regular files or one selected directory. Keep file shares flat. Limit directory browsing to the shared root and its descendants. Use opaque guest IDs scoped to each share. Never expose parent folders, unshared siblings or other shares.
- Enforce session, share, permission and file identity checks on the server. Upload, Download and Delete are independent grants that default to off for each share. Require Download for original-file downloads and all guest ZIP exports. View access includes supported previews.
- Keep guest uploads in a private per-share inbox until the owner explicitly publishes them. Use `os.Root` for filesystem access. Reject unsafe paths and overwrites. Hide partial uploads and publish only completed files.
- Keep shares in memory. Use a 60-minute default deadline and allow 1 to 1440 minutes. Only an explicit No expiry choice removes the share deadline. Guest codes and deletion confirmations still expire. Cancel active transfers on expiry, revocation or shutdown.
- Require a fresh, single-use confirmation bound to the session, share and target for file or directory deletion. Recheck permissions and target identity within the 30-second confirmation window. Protect drive, explorer and shared roots. Only the owner or an approved guest with Delete permission may delete subdirectories within their scope. File-only shares never grant directory access. Reject trees containing links, partial uploads or active transfers.
- Keep credentials, live invitations, private file paths and personal data out of logs, screenshots and commits.

## Workflow

Read the task and relevant code. Identify assumptions and acceptance checks before editing. Keep changes focused. Run the baseline, reproduce each defect with a focused test before changing production code, then rerun the test and relevant regressions. Report native results, cross-builds and skipped checks separately. Leave commits and publication to the owner unless explicitly requested.

## Checks

Once implemented, run gofmt on changed Go files, go test ./..., go vet ./..., and go test -race ./... where supported. Run npm ci and npm test in the tunnel helper directory when modifying it. Document platform prerequisites in the README. Exercise the local demo without Node.js before release.

## Evidence

At the end of a task, summarize the decision, files changed, commands run, results, and open questions. The owner records the actual model, reasoning effort, stage and commit in the Evidence Pack. Use only observed values.
