plugins {
    id("com.android.application") version "8.13.1"
    id("org.jetbrains.kotlin.android") version "2.3.0"
}

android {
    namespace = "com.cognos"
    compileSdk = 36

    defaultConfig {
        applicationId = "com.cognos"
        // 27 (was 26): GenieX Android SDK requires minSdk 27.
        minSdk = 27
        targetSdk = 34
        versionCode = 42
        versionName = "4.2.0"
    }

    // Optional release signing from CI secrets (v4.1): set
    // COGNOS_KEYSTORE (path), COGNOS_KEY_ALIAS, COGNOS_KEY_PASSWORD,
    // COGNOS_STORE_PASSWORD in the environment. Absent ⇒ unsigned
    // release (never mislabelled — CI names artifacts honestly).
    signingConfigs {
        create("release") {
            val ks = System.getenv("COGNOS_KEYSTORE")
            if (!ks.isNullOrBlank()) {
                storeFile = file(ks)
                storePassword = System.getenv("COGNOS_STORE_PASSWORD") ?: ""
                keyAlias = System.getenv("COGNOS_KEY_ALIAS") ?: ""
                keyPassword = System.getenv("COGNOS_KEY_PASSWORD") ?: ""
            }
        }
    }

    buildTypes {
        release {
            signingConfig = signingConfigs.getByName("release")
            isMinifyEnabled = false
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro"
            )
        }
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}

kotlin {
    compilerOptions {
        jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
    }
}

dependencies {
    implementation("androidx.appcompat:appcompat:1.7.0")
    // v4 Stage G3: WorkManager periodic sync (Android 15/16 compliant
    // replacement for timed pings) + coroutines for the worker.
    implementation("androidx.work:work-runtime-ktx:2.10.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.9.0")
    // v4.2: GenieX — Qualcomm's on-device LLM runtime (Hexagon NPU via
    // llama.cpp GGUF or QAIRT bundles). Developer-preview API: version
    // pinned deliberately; bump only with bridge re-verification.
    // Ships arm64-v8a native libs; no NDK needed.
    implementation("com.qualcomm.qti:geniex-android:0.13.0")
}
