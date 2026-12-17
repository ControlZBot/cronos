> **UI REMAKE IN PROGRESS** — read `UI-REMAKE-PLAN.md` first. New UI: glass (Haze), chat-first, no bottom bar. Steps 0–4 done; continue at the next unchecked step.

# Cronos (cognos) — AI handoff: ship this to GitHub, get the APK built

You are the AI receiving this zip. You have shell + git access. Your job is
simple: unpack, push the source to GitHub, trigger the repo's existing
GitHub Actions workflow, wait for it to finish, and tell the user where the
APK is. Do **not** invent a new build system and do not try to build the APK
locally unless you genuinely have the Android SDK/JDK 17/NDK installed — the
workflow in `.github/workflows/release.yml` is the supported path.

This package was rebuilt after the latest local-Linux hardening, Android
instant-crash hardening, and More-sheet fixes. Use this zip, not an older
4.2.0 source zip.

## 1. What is in this zip

Top-level folder: `cognos-4.2.0/`

Included:

- `main.go`, `go.mod`, `go.sum`
- `internal/` — Go daemon packages (API, agent, store/memory, inference,
  download manager, local Linux environment, MCP, daemon bootstrap, etc.)
- `web/` — TypeScript/Vite web UI source and lockfile. `web/dist` is rebuilt
  by CI because `main.go` embeds it.
- `android/` — Kotlin/Compose Android app, Gradle wrapper, JNI Go bridge in
  `android/jni/jni.go`, and unit tests.
- `.github/workflows/release.yml` — GitHub Actions release/APK workflow.
- `build-release.sh`, `install.sh`, `README.md`, `AGENTS.md`,
  `EXPANDED_SPEC.md`, `.gitignore`
- This file: `AI-HANDOFF.md`

Deliberately excluded (CI rebuilds these or they are secrets/runtime data):

- `data/` (may contain API token/database)
- `uploads/` (user-supplied blobs, including license-restricted QAIRT zips)
- `models/`, `*.gguf`
- `tmp/` (local probes/diagnostics)
- `dist/`, `dist-apk/`
- `web/node_modules/`, `web/dist/`
- `android/.gradle/`, `android/app/build/`, `android/local.properties`
- `android/app/src/main/jniLibs/**/*.so` (CI builds `libcognos.so`)
- all `*.apk`, `*.idsig`, old source zips, and `cognos-bin`

## 2. Unpack and inspect

```sh
unzip cognos-4.2.0-source.zip
cd cognos-4.2.0
ls -la
cat AI-HANDOFF.md
cat .github/workflows/release.yml
```

Confirm these files exist before pushing:

```sh
test -x android/gradlew
test -f android/gradle/wrapper/gradle-wrapper.jar
test -f android/gradle/wrapper/gradle-wrapper.properties
test -f .github/workflows/release.yml
test -f android/jni/jni.go
```

If `android/gradlew` lost its executable bit during unzip/transfer, fix it
before committing:

```sh
chmod +x android/gradlew
# after git add, if needed:
git update-index --chmod=+x android/gradlew
```

## 3. Optional local sanity checks

These are optional if the receiving environment is only being used to push
to GitHub. Run them if Go/Node are available; do not block forever on local
toolchain issues — CI is the authoritative build gate.

```sh
go test -tags sqlite_fts5 -count=1 ./...
npm --prefix web ci
npm --prefix web run build
go build -buildvcs=false -tags sqlite_fts5 -trimpath -o /tmp/cognos-bin .
node tmp/ui_smoke.mjs
```

Important:

- The Go FTS5 tag is load-bearing: `-tags sqlite_fts5`.
- Local PRoot builds also need `-buildvcs=false`.
- Run the web build before a local Go build because `main.go` embeds
  `web/dist`.
- `tmp/ui_smoke.mjs` is only present if the full workspace `tmp/` folder was
  included by the sender; in this clean source zip it may not exist. If it is
  absent, skip that one check.

The sandbox that produced this package verified:

- full Go suite green
- web production build green
- UI smoke 133/133 when the smoke script was present
- real Alpine 3.20.3 minirootfs install + exec through the hardened Linux
  code path

Kotlin compilation was **not** run in the sandbox because it has no JVM.
GitHub Actions must compile/test/lint the Android app.

## 4. Push to GitHub

If this is a fresh repo:

```sh
git init -b main
git add -A
git status --short
git commit -m "Cronos 4.2.0 — hardened Linux, Android startup fixes, More sheet fixes"
git remote add origin https://github.com/<OWNER>/<REPO>.git
git push -u origin main
```

If the GitHub repo/remote is unknown, ask the user for the exact
`OWNER/REPO`. Do not guess a public repo name.

If this is an existing repo, copy/replace the source files, review
`git status`, then commit and push normally. Keep `.gitignore` — it protects
tokens, databases, keystores, uploads, models, APKs, build outputs, and
CI-built `.so` files.

Never commit:

- `data/` or the daemon token
- `*.db`, `*.db-shm`, `*.db-wal`
- `*.jks`, `*.keystore`, `keystore.jks`
- `uploads/` (includes license-restricted Qualcomm QAIRT material)
- `*.gguf`, downloaded models
- `android/local.properties`
- `*.apk`, `*.aab`, `*.idsig`
- `android/app/src/main/jniLibs/**/*.so`
- `cognos-bin`

## 5. Trigger GitHub Actions

Pick exactly one trigger.

### Option A — manual dispatch (recommended for a test APK)

GitHub UI:

1. Open the repo.
2. Go to **Actions**.
3. Open workflow **release**.
4. Click **Run workflow**.
5. Choose branch `main`.
6. Enter version `4.2.0` if prompted.
7. Click **Run workflow**.

CLI equivalent, if `gh` is authenticated:

```sh
gh workflow run release --ref main -f version=4.2.0
```

Manual dispatch builds artifacts but does not create a GitHub Release.

### Option B — tag push (recommended for a distributable build)

```sh
git tag v4.2.0
git push origin v4.2.0
```

Pushing a `v*` tag runs the same workflow and then creates a GitHub Release
named `v4.2.0` with:

- `dist/cognos-4.2.0-linux-arm64.tar.gz`
- `dist/cognos-4.2.0-linux-amd64.tar.gz`
- `cognos-android-debug.apk` **or** `cognos-android-release.apk`
- `checksums.txt`

Only use the tag path if the user wants a release. Do not create multiple
identical tags just to test.

## 6. Watch the workflow

Use the GitHub UI or:

```sh
gh run watch
```

The workflow has three main jobs:

1. **`test`**
   - `go test -tags sqlite_fts5 -count=1 ./...`
   - `npm --prefix web ci` (fallback `npm install`)
   - `npm --prefix web run build`
   - `npx --prefix web tsc --noEmit -p web/tsconfig.json`

   If this job fails, later jobs do not run (`needs: test`). Read the failed
   step log, fix the source, commit, push, and rerun.

2. **`build`**
   - Cross-compiles Linux tarballs for arm64 and amd64 through
     `build-release.sh`.
   - Uploads `cognos-linux-arm64` and `cognos-linux-amd64` artifacts.

3. **`apk`**
   - Sets up JDK 17, Android platform/build-tools 36, and NDK 27.
   - Builds the embedded Go daemon shared library:

     ```sh
     GOOS=android GOARCH=arm64 CGO_ENABLED=1 CC="$NDK_BIN" \
       go build -buildmode=c-shared -tags "sqlite_fts5 androidjni" -trimpath \
       -o android/app/src/main/jniLibs/arm64-v8a/libcognos.so ./android/jni
     ```

   - Verifies `libcognos.so` exists and is non-empty.
   - Runs Android unit tests and lint:

     ```sh
     cd android
     ./gradlew :app:testDebugUnitTest :app:lintDebug --stacktrace
     ```

   - Builds either:
     - release APK if all keystore secrets are configured, or
     - debug-signed APK if they are not.
   - Uploads the APK as workflow artifact `cognos-apk-debug` or
     `cognos-apk-release`.

Signing rules:

- Release-signed only if these repo secrets exist:
  `KEYSTORE_BASE64`, `KEY_ALIAS`, `KEY_PASSWORD`, `STORE_PASSWORD`.
- Otherwise the workflow intentionally builds a **debug-signed** APK and
  logs `APK_KIND=debug`. That is expected. Do not commit a keystore to work
  around it.
- Tell the user honestly whether the APK is debug-signed or release-signed.

## 7. Download and verify the APK

Manual dispatch:

1. Open the completed workflow run.
2. Go to **Artifacts**.
3. Download `cognos-apk-debug` or `cognos-apk-release`.
4. Inside the downloaded artifact zip is:
   - `cognos-android-debug.apk`, or
   - `cognos-android-release.apk`

Tag/release path:

1. Open the repo **Releases** page.
2. Open release `v4.2.0`.
3. Download `cognos-android-debug.apk` or `cognos-android-release.apk`.
4. Optionally download `checksums.txt` and verify:

   ```sh
   sha256sum -c checksums.txt
   ```

For the user, the final deliverable should be renamed or presented clearly
as `cronos APK.apk` if they ask for that exact filename. Keep the original
hash unchanged when renaming:

```sh
cp cognos-android-debug.apk "cronos APK.apk"
sha256sum cognos-android-debug.apk "cronos APK.apk"
```

The two hashes must match.

## 8. If CI fails

- **Go test failure:** open the `test` job log, reproduce locally if possible:
  `go test -tags sqlite_fts5 -count=1 ./...`
- **Web build/type failure:** run `npm --prefix web run build` and
  `npx --prefix web tsc --noEmit -p web/tsconfig.json`.
- **NDK clang not found:** this is a workflow/environment issue. The workflow
  searches `$ANDROID_SDK_ROOT/ndk` for `aarch64-linux-android27-clang*`.
  Do not replace the workflow with ad-hoc local commands unless the user asks.
- **Gradle wrapper missing:** ensure `android/gradlew` is executable and
  `android/gradle/wrapper/gradle-wrapper.jar` exists. The workflow hard-fails
  without them on purpose.
- **Kotlin compile/test failure:** fix the Kotlin source and rerun. Pay
  special attention to:
  - JNI names/signatures must match between Kotlin and Go.
  - Kotlin declares `@JvmStatic external fun nativeStart/nativeStop/nativeRunning`.
  - Go registers the same names in `android/jni/jni.go`.
- **Lint failure:** fix the reported Android lint issue; do not disable lint
  globally just to force a green build.

## 9. Versioning

Current version is `4.2.0`. It appears in:

- `internal/version/version.go` — `Version = "4.2.0"`
- `android/app/build.gradle.kts` — `versionName = "4.2.0"`, `versionCode = 42`
- workflow dispatch input or git tag `v4.2.0`

If bumping version, update all three consistently. CI also stamps the Go
binary through linker flags in `build-release.sh`.

## 10. Regression notes included in this source snapshot

Do not remove these protections when fixing CI issues:

- Local Linux installs are staged, path-clamped, symlink-aware, health
  checked, and only swapped into place after validation.
- Alpine rootfs and proot-next downloads are hash-pinned; extraction/install
  failures fail the download job instead of reporting false success.
- proot-next remains opt-in (`COGNOS_PROOT_NEXT=1`) and probe-gated because
  it hangs under the dev sandbox's PRoot.
- Android startup paths were hardened after an instant-crash report:
  foreground-service start failures are guarded, view-model casts are safe,
  GenieX model auto-load is deferred, and startup breadcrumbs are written to
  `filesDir/crash.log`.
- Web/Android “More” fixes include sheet close/focus behavior, active-state
  highlighting, masked token entry, blank-token rejection, and duplicate
  install prevention.
- Honesty rules remain: unverified downloads are labelled unverified; device
  signals that PRoot hides are reported unknown rather than fabricated.

## 11. Final report to the user

When done, report:

1. Trigger used: manual dispatch or tag `v4.2.0`.
2. Workflow run URL.
3. Whether tests passed.
4. APK filename downloaded.
5. Whether it is debug-signed or release-signed.
6. Where to download it (workflow artifact or GitHub Release).
7. SHA-256 hash if available.
8. If renamed to `cronos APK.apk`, confirm the renamed file hash matches the
   original APK hash.

Do not claim success until the workflow is green and the APK artifact/release
asset actually exists.
