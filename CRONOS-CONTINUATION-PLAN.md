# Cronos continuation plan

Written 2026-12-22. This handoff is for the next AI/developer session. Read the user's `CODESPACES-HANDOFF.md` completely before making further changes.

## 1. Mission

Make Cronos work end to end and prove each result with commands and outputs:
1. Local GenieX/Qualcomm NPU model install, load, and chat on the owner's Snapdragon phone.
2. OpenRouter and other OpenAI-compatible provider setup, model selection, streaming chat, and useful error reporting.
3. Go daemon, Android app, web UI, tests, lint, APK packaging, and emulator/device reliability.

## 2. Binding anti-hallucination rules

1. **Evidence or it did not happen.** Say “passes”, “fixed”, or “works” only after running the command and reading its output. Quote exit code and key output lines.
2. Mark every statement as `VERIFIED` (ran it), `READ` (read source), or `HYPOTHESIS` (untested). Never present a hypothesis as a cause.
3. **Do not invent APIs.** Inspect real GenieX/Qualcomm/AndroidX/OkHttp/kotlinx JAR/AAR APIs before calling symbols. Read the Go route table before using daemon endpoints.
4. Do not assume previous AI edits are correct. Kotlin edits described in the original handoff were uncompiled at the time they were written; treat them as drafts until the current compile/tests pass.
5. No silent scope changes. Fix the bug found; avoid subsystem rewrites. Put larger refactors in a later plan.
6. Never delete or weaken a test to make it pass. If a test is wrong, explain why and preserve its intent.
7. Never print, log, commit, or paste API keys or the daemon token. Read keys from environment variables only and redact any log line that could contain a secret.
8. Qualcomm/GenieX/QAIRT binaries are license-restricted. Do not download, vendor, or commit them.
9. Reproduce before fixing and rerun the reproduction after. Without before/after evidence, a fix is a hypothesis.
10. If Codespaces/Actions cannot test NPU or real-phone behavior, say so and add host diagnostics/tests around the logic instead.
11. Keep `HANDOFF-LOG.md` append-only: date, command, result, conclusion. Commit it.

## 3. Current verified state

- The source of truth used by the updated Actions workflows is `cronos-full-source (1).zip`, blob SHA `9a392006744e7f6141d527e5187a304bbc8b63c2`.
- Host run #77 (`51120581380`): Phase 0 source validation and web build/TypeScript passed. Go formatting is informational now; Go vet/tests/build were in progress at the last inspection. Phase 3 fake-provider smoke test had not started yet.
- Release run #132 (`51120139677`): frontend/TypeScript and Go FTS5 tests passed; Linux AMD64/ARM64 package builds passed. Android setup pinned Go 1.24.13 and NDK 27.2.12479018 successfully. Gradle compile/unit-tests/lint/APK/signature verification were in progress at the last inspection.
- Release run #129 produced a debug APK and Linux artifacts, but it used Go 1.26.12 and NDK 27.3.13750724 and omitted Android unit tests/lint. Do not treat it as the final handoff build.
- The old `cronos-ci.yml` contained duplicate top-level `android` job IDs. It has been replaced by one host validation job.
- The web dependency install reported 2 npm audit findings (1 moderate, 1 critical). Updated host CI captures the audit JSON; package names and fixes still need inspection.
- No current run has verified GenieX/NPU operation on the ROG Phone or real OpenRouter requests.

## 4. Current workflow configuration

- `.github/workflows/release.yml` builds from the uploaded full-source ZIP, pins Go 1.24.13 and NDK 27.2.12479018, records runner resources, uses `gradle.properties` for Gradle/Kotlin JVM memory, uses detected CPU count for worker allocation, runs Kotlin compile + unit tests + lint, assembles APK, verifies `lib/arm64-v8a/libcognos.so`, verifies APK signature with `apksigner`, and records package metadata.
- `.github/workflows/cronos-ci.yml` runs Phase 0, web build/TypeScript, Go formatting report, Go vet/tests/build, then the fake OpenAI streamed-chat smoke test. It redacts daemon tokens from failure output and does not upload raw daemon logs.
- Runner resources are dynamically used from `ubuntu-latest`; no paid larger runner was selected. If a larger runner is considered, establish availability and cost first rather than silently increasing spend.

## 5. Next five concrete steps

1. **Finish host run #77.** Inspect the Go vet/test/build output. If it passes, continue to Phase 3. If it fails, reproduce the exact failing command in a clean source extraction and fix only the demonstrated issue. Do not treat gofmt warnings as test failures.
2. **Finish release run #132.** Inspect `runner-resources.txt`, `gradle.log`, unit-test results, lint report, signer report, and APK package metadata from the `cronos-android-diagnostics` artifact. If Gradle fails, fix the exact reported error and rerun. If it passes, download the APK artifact and verify its SHA256.
3. **Complete Phase 3 and investigate npm audit.** Confirm the fake provider is registered and the chat stream emits `delta` and `done`. Inspect the captured fake-provider script, `internal/infer/chat.go`, and existing tests. Extend the fake provider and Go tests for HTTP 401/402/404, in-stream error, empty stream, slow first token, tool-call response, malformed JSON, and mid-stream disconnect. Capture npm audit JSON and identify the vulnerable packages; do not run `npm audit fix --force` blindly.
4. **Run Phase 4 and Phase 5 where possible.** If `OPENROUTER_API_KEY` is configured as an Actions secret, read it only through the environment and follow the actual provider preset/test routes in source. Try at least two model IDs, capture redacted errors, and never print the key. Run the existing Android emulator install workflow on a KVM-enabled GitHub runner; inspect install, launch, daemon, health, onboarding, and logcat evidence.
5. **Complete Phase 6–8.** Add/verify one redacted diagnostics export for app version, daemon uptime, recent log, GenieX bridge health, device/SoC/Android version, and last chat error. Document exact phone-side reproduction steps for the NPU issue. Audit UI touch targets, accessibility, state restoration, IME overlap, narrow widths, large fonts, back navigation, and empty/error/loading states. Then rerun Go + Android tests/lint/APK build from a clean checkout.

## 6. Ranked remaining issues

- **P1 — Local model / NPU chat:** reported “The reply was cut off before it started.” Hypotheses include GenieX native crash, daemon fatal exit, foreground-service lifecycle, client cancellation, or bridge port/token mismatch. None is proven. Cannot reproduce the vendor NPU runtime in generic Actions.
- **P2 — Real cloud chat:** OpenRouter was reported not working; exact upstream error is not yet captured. Use the provider Test endpoint and recent redacted daemon log before theorizing.
- **P3 — Android compile/test/lint state:** current expanded run #132 is the first to test the pinned toolchain and the requested Android test/lint tasks together. Its result must be inspected.
- **P4 — Go formatting drift:** the source archive contains multiple Go files reported by gofmt. CI now reports these without rewriting source; decide whether to format them in a dedicated, reviewed source change after correctness tests.
- **P5 — Web dependency vulnerabilities:** npm audit reported one critical and one moderate finding; identify exact packages and safe upgrade paths.
- **P6 — UI/UX sweep:** known earlier observations include top-bar crowding on narrow phones, onboarding wording, no inline model picker in chat, and a minimal Providers page. Reassess on a fresh build before changing.

## 7. Exact reproduction commands

From the extracted source root:

```bash
java -version
go version
node --version
echo "$ANDROID_HOME"
ls "$ANDROID_HOME/ndk" "$ANDROID_HOME/platforms" "$ANDROID_HOME/build-tools"
ls -l /dev/kvm || echo "no kvm"

mkdir -p web/dist && echo '<!doctype html>' > web/dist/index.html
go vet -tags sqlite_fts5 ./...
go test -tags sqlite_fts5 ./internal/...

cd android
./gradlew --no-daemon :app:compileDebugKotlin --stacktrace
./gradlew --no-daemon :app:testDebugUnitTest
./gradlew --no-daemon :app:lintDebug
./gradlew --no-daemon :app:assembleDebug
unzip -l app/build/outputs/apk/debug/*.apk | grep libcognos
```

For host fake-provider reproduction, follow the original `CODESPACES-HANDOFF.md` Phase 3 commands exactly and redact all logs before sharing.

## 8. Not yet verified

- Actual CPU/RAM allocation of the latest Android runner until `runner-resources.txt` is inspected.
- Android compile/unit-test/lint/APK/signature result from run #132.
- Host Go vet/tests/build and fake-provider stream result from run #77.
- Real OpenRouter chat, emulator installation, physical-device install, and Qualcomm NPU inference.
- Whether the previous AI's manually reconstructed data-layer and Kotlin changes are correct beyond the new compile/test evidence.

When you finish, write your own continuation plan.
