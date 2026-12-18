plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.android)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
}

android {
    namespace = "com.cognos"
    compileSdk = 36

    defaultConfig {
        applicationId = "com.cognos"
        // 27 (was 26): GenieX Android SDK requires minSdk 27.
        minSdk = 27
        // 36: Compose redesign raises targetSdk deliberately (plan Stage 2) —
        // edge-to-edge, predictive back, FGS and permission behavior are
        // verified against API 36 semantics in CI + on-device milestones.
        targetSdk = 36
        versionCode = 43
        versionName = "4.2.1"
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
        vectorDrawables {
            useSupportLibrary = true
        }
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
    // Kotlin 2.3 removed kotlinOptions{ jvmTarget:String } — compilerOptions DSL.
    kotlin {
        compilerOptions {
            jvmTarget.set(org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17)
        }
    }

    buildFeatures {
        compose = true
    }

    packaging {
        // Diagnostic-only switch: produce a small APK with the same package,
        // manifest, DEX, and debug signer but without bundled native libraries.
        // It is for install-failure isolation only; native AI features cannot run.
        jniLibs {
            if (providers.gradleProperty("cronosDiagnosticNoNative").orNull == "true") {
                excludes += "**/*.so"
            }
        }
        resources {
            excludes += "/META-INF/{AL2.0,LGPL2.1}"
        }
    }
}

dependencies {
    // Compose (versions pinned by the BOM in the catalog) + Material 3.
    implementation(platform(libs.androidx.compose.bom))
    implementation(libs.androidx.compose.ui)
    implementation(libs.androidx.compose.ui.graphics)
    implementation(libs.androidx.compose.material3)
    implementation(libs.androidx.compose.material.icons.extended)
    implementation(libs.androidx.graphics.shapes)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.navigation.compose)
    implementation(libs.androidx.window)
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.splashscreen)
    implementation(libs.haze)
    debugImplementation(libs.androidx.compose.ui.tooling)
    debugImplementation(libs.androidx.compose.ui.test.manifest)

    // Networking + serialization.
    implementation(libs.okhttp)
    implementation(libs.kotlinx.serialization.json)
    implementation(libs.kotlinx.coroutines.android)

    // v4 Stage G3: WorkManager periodic sync (Android 15/16 compliant
    // replacement for timed pings) + coroutines for the worker.
    implementation(libs.androidx.work.runtime.ktx)

    // v4.2: GenieX — Qualcomm's on-device LLM runtime (Hexagon NPU via
    // llama.cpp GGUF or QAIRT bundles). Developer-preview API: version
    // pinned deliberately; bump only with bridge re-verification.
    // Ships arm64-v8a native libs; no NDK needed.
    implementation(libs.geniex.android)

    // Tests.
    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
    androidTestImplementation(libs.androidx.junit)
    androidTestImplementation(libs.androidx.espresso.core)
    androidTestImplementation(platform(libs.androidx.compose.bom))
    androidTestImplementation(libs.androidx.compose.ui.test.junit4)
}

// The native redesign drops AppCompat (ComponentActivity + Compose). Keep the
// dependency out entirely so no AppCompatActivity can creep back in.
