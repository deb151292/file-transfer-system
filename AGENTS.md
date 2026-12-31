# File transfer system

Support Windows, macOS and Linux hosts using Go 1.25 or later. Run the baseline and reproduce defects with focused tests before changing production code. Rerun relevant regressions and report native results, cross-builds and skipped checks separately.

- Keep the owner on 127.0.0.1:8080 and the separate guest router on 127.0.0.1:8081 by default. Only explicit LAN mode may bind the guest to 0.0.0.0:8081. Use the configured PC IPv4 address for guest links, QR codes and exact Host and Origin checks. Use only synthetic files in temporary directories for development and tests.
- Send an authenticated, same-origin owner heartbeat on load and every 3 seconds. Start the shared 15-second deadline on the first valid heartbeat. Only owner heartbeats extend it. Use the same bounded cleanup for timeout and Ctrl+C, cancel transfers and wait for the tunnel helper. Test deadlines with a virtual clock.
- Require a fresh confirmation for file or directory deletion. Protect explorer and shared roots. Only the owner or an approved guest with Delete permission may delete subdirectories within their scope. File-only shares never grant directory access. Guest deletion defaults to off. Reject trees containing links, partial uploads or active transfers.
- Enforce session, origin, share, permission and file identity checks on the server. Use os.Root for shared file access.
- Only the authenticated owner may select a trusted root, create folders or manage shares. Selecting a root grants no guest access.
- Share only explicitly selected regular files or one explicitly selected directory. File shares stay flat. Keep guest IDs opaque and scoped to the share. Never expose parents, siblings or other shares. Only an explicit No expiry choice removes the share deadline. Keep invitation and confirmation deadlines.
- Require a separate guest code and owner approval for each session. Keep guest codes out of links, QR codes and logs. Enforce Download permission for all guest ZIP exports.
- Upload, download and delete are independent, opt-in grants. Guest uploads stay in a private per-share inbox until the owner explicitly publishes them.
