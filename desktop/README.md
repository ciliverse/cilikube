# CiliKube Desktop

[Download v1.8.0-desktop.1](https://github.com/ciliverse/cilikube/releases/tag/v1.8.0-desktop.1). The Electron app launches the bundled Go API and React console on a loopback port. Use **Connect cluster** to select a kubeconfig context.

| Platform | Package |
| --- | --- |
| Windows x64 | `CiliKube-1.8.0-win-x64-setup.exe` or `CiliKube-1.8.0-win-x64-portable.exe` |
| macOS Apple Silicon | `CiliKube-1.8.0-mac-arm64.dmg` |
| macOS Intel | `CiliKube-1.8.0-mac-x64.dmg` |
| Linux x64 | `CiliKube-1.8.0-linux-x86_64.AppImage` |

Verify the file against `SHA256SUMS` in the desktop release before opening it. Use `Get-FileHash -Algorithm SHA256` on Windows, `shasum -a 256` on macOS or `sha256sum` on Linux. These builds are unsigned. Linux users may need FUSE 2 and must make the AppImage executable.

On a fresh installation sign in with `admin` / `12345678` and change the password immediately. Quit the app and back up the entire application data directory before an upgrade. It contains the local database and configuration, including the keys that protect saved credentials.

## Native builds

Use Node.js 24, pnpm 10.33.0, Go 1.26+ and a native C compiler for SQLite. From the repository root, use Bash or Git Bash.

```bash
pnpm --dir web install --frozen-lockfile
pnpm --dir web build
pnpm --dir desktop install --frozen-lockfile
mkdir -p build/desktop
CGO_ENABLED=1 go build -trimpath -ldflags "-w -s" -o "build/desktop/cilikube$(go env GOEXE)" ./cmd/server

# Pick the command for the current OS and CPU.
pnpm --dir desktop pack:win
pnpm --dir desktop pack:mac
pnpm --dir desktop pack:mac:x64
pnpm --dir desktop pack:linux
```

Each packaging command stages the console, server, authorization model and bundled plugins. Output goes to `desktop/release/`. The [workflow](../.github/workflows/release-desktop.yml) builds native sidecars with revision metadata and runs a disposable login and cluster check. Manual runs only create workflow artifacts. A tag such as `v1.8.0-desktop.1` publishes all five verified packages together with checksums.

## Runtime configuration

| Variable | Value set by Electron |
| --- | --- |
| `CILIKUBE_DESKTOP` | `1` |
| `CILIKUBE_ADDR` | `127.0.0.1:<port>` |
| `CILIKUBE_CONFIG` | Configuration under Electron `userData` |
| `CILIKUBE_WEB_ROOT` | Packaged `resources/web` |
| `CILIKUBE_CASBIN_MODEL` | Packaged `resources/pkg/auth/model.conf` |
