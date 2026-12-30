# File transfer system

- Keep the owner and guest routers on separate loopback ports. Use only synthetic files in temporary directories for development and tests.
- The PC owner and a paired guest may permanently delete individual regular files after explicit confirmation. Guest deletion defaults to off and requires an explicit owner grant for the current share.
- Enforce session, origin, share, permission and file identity checks on the server. Use os.Root for shared file access.
- Only the authenticated owner may select a trusted root, create folders or manage shares. Selecting a root grants no guest access.
- Share only explicitly selected regular files or one explicitly selected directory. File shares stay flat. Directory shares allow browsing within that directory only. Keep guest IDs opaque and scoped to the share. Never expose parents, siblings or other shares.
- Require a separate guest code and owner approval for each session. Keep guest codes out of links, QR codes and logs. Enforce Download permission for all guest ZIP exports.
- Upload, download and delete are independent, opt-in grants. Guest uploads stay in a private per-share inbox until the owner explicitly publishes them.
