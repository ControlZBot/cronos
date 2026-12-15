# Cognos 4.2.0

Upload `cognos-4.2.0-source.zip` to the repository root and commit it to `main`. The **Import Cognos source and build APK** GitHub Actions workflow will validate and extract the source archive, commit the imported source tree to `main`, build the Android debug APK, and publish the APK and SHA-256 checksum as workflow artifacts.

The APK is debug-signed, not a production release-signed APK. Download it from the successful workflow run's **Artifacts** section.