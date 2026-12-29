`desktop-secret` goes here in release builds only: the client secret of OpenBar's
"Desktop app" at Google, which `tools/release.go build` writes and takes away again.
Git ignores it. A build without it offers no Google sign-in on computers; iPhone
and iPad need none.
