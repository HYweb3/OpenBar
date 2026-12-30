`desktop-secret` goes here in release builds only: the client secret of OpenBar's
"Desktop app" at Google, which `tools/release.go build` writes and takes away again.
Git ignores it. Local desktop builds still offer Google sign-in using PKCE with a
loopback redirect and the public desktop client ID, with no secret; if Google
requires a secret for that client, put your own OAuth client JSON at
`~/.config/openbar-google/desktop.json` (an "installed" client with `client_id`
and `client_secret`, enabled for the Drive appData scope), which overrides both
the ID and the secret. iPhone and iPad need none of these.
