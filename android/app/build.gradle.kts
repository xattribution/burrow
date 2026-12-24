plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
    alias(libs.plugins.roborazzi)
}

// Release builds take their version from the tag (v1.2.3 -> 1.2.3) and are signed
// with the key in the CI secrets; local builds are debug-signed.
val versionTag = System.getenv("BURROW_VERSION")?.removePrefix("v")?.takeIf { it.isNotBlank() } ?: "0.1.0-dev"
val versionParts = Regex("""^(\d+)\.(\d+)\.(\d+)""").find(versionTag)?.destructured?.toList()?.map { it.toInt() } ?: listOf(0, 1, 0)

/**
 * The app comes in two editions, which install side by side:
 * - burrow: for people with a self-hosted Burrow. Pairs with it, has no accounts, and
 *   updates itself from this project's GitHub releases.
 * - netspline: the consumer edition. Accounts through a Connect server, pairs with a
 *   self-hosted Burrow too, and never updates itself: those releases are of the other app.
 * Everything that names the consumer edition on Android is in the line of `editions` below;
 * the flavor's own name only shows up in task and file names. After a store upload the id
 * can't change, and links made with the old scheme stop opening the app.
 */
class Edition(val id: String, val appName: String, val scheme: String, val connectUrl: String, val selfUpdate: Boolean)

// The Connect server the consumer edition signs in to; BURROW_CONNECT_URL names another.
val connectUrl = providers.environmentVariable("BURROW_CONNECT_URL").getOrElse("").trim().trimEnd('/').ifEmpty { "https://connect.netspline.com" }
require(Regex("https?://[A-Za-z0-9.:-]+").matches(connectUrl)) { "BURROW_CONNECT_URL must look like https://connect.example.com" }

val editions = mapOf(
    "burrow" to Edition("io.github.xattribution.burrow", "Burrow", "burrow", connectUrl = "", selfUpdate = true),
    "netspline" to Edition("com.netspline.app", "Netspline", "netspline", connectUrl, selfUpdate = false),
)

android {
    namespace = "io.github.xattribution.burrow"
    compileSdk {
        version = release(37) { minorApiLevel = 2 }
    }

    defaultConfig {
        minSdk = 29
        targetSdk = 36
        versionName = versionTag
        versionCode = versionParts[0] * 1_000_000 + versionParts[1] * 1_000 + versionParts[2]
        vectorDrawables.useSupportLibrary = true
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
    }

    flavorDimensions += "edition"
    productFlavors {
        editions.forEach { (flavor, e) ->
            create(flavor) {
                isDefault = flavor == "burrow"
                dimension = "edition"
                applicationId = e.id
                manifestPlaceholders += mapOf("appName" to e.appName, "scheme" to e.scheme)
                buildConfigField("String", "APP_NAME", "\"${e.appName}\"")
                buildConfigField("String", "SCHEME", "\"${e.scheme}\"")
                buildConfigField("String", "CONNECT_URL", "\"${e.connectUrl}\"")
                buildConfigField("boolean", "SELF_UPDATE", "${e.selfUpdate}")
            }
        }
    }

    signingConfigs {
        create("release") {
            val ks = System.getenv("ANDROID_KEYSTORE_FILE")
            if (ks != null) {
                storeFile = file(ks)
                storePassword = System.getenv("ANDROID_KEYSTORE_PASSWORD")
                keyAlias = System.getenv("ANDROID_KEY_ALIAS")
                keyPassword = System.getenv("ANDROID_KEYSTORE_PASSWORD")
                storeType = "pkcs12"
            }
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            signingConfig = if (System.getenv("ANDROID_KEYSTORE_FILE") != null) signingConfigs.getByName("release") else signingConfigs.getByName("debug")
        }
    }

    // a real Connect server and real devices, shared with :shared's tests
    sourceSets.getByName("test").kotlin.srcDir("../shared/src/testWorld/kotlin")

    buildFeatures {
        compose = true
        buildConfig = true
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    packaging {
        // compressed in the APK: the tethersys library is most of its size otherwise
        jniLibs.useLegacyPackaging = true
        resources.excludes += setOf("META-INF/versions/9/OSGI-INF/MANIFEST.MF", "META-INF/DEPENDENCIES", "META-INF/LICENSE*", "META-INF/NOTICE*", "META-INF/*.kotlin_module")
    }

    testOptions {
        unitTests.isIncludeAndroidResources = true
        unitTests.all {
            it.systemProperty("robolectric.graphicsMode", "NATIVE")
            it.systemProperty("robolectric.logging", "stdout")
            it.systemProperty("burrow.repo", rootProject.projectDir.parentFile.absolutePath)
            // tether/build.sh puts a host build of the tethersys library here
            it.systemProperty("jna.library.path", rootProject.projectDir.resolve("tether/build/host").absolutePath)
            it.maxHeapSize = "3g"
            it.testLogging.exceptionFormat = org.gradle.api.tasks.testing.logging.TestExceptionFormat.FULL // CI's log says what was on the screen
            // Robolectric reaches into JDK internals on newer JDKs
            it.jvmArgs("--add-exports=java.base/jdk.internal.access=ALL-UNNAMED", "--add-exports=java.base/jdk.internal.ref=ALL-UNNAMED", "--add-opens=java.base/jdk.internal.access=ALL-UNNAMED", "--add-opens=java.base/java.io=ALL-UNNAMED", "--add-opens=java.base/java.lang=ALL-UNNAMED", "--add-opens=java.base/java.nio=ALL-UNNAMED", "--add-opens=java.base/java.util=ALL-UNNAMED")
        }
    }

    lint {
        abortOnError = true
        checkReleaseBuilds = true
        disable += setOf("GradleDependency", "NewerVersionAvailable", "AndroidGradlePluginVersion", "ObsoleteLintCustomCheck")
    }
}

// Phones are arm64. The x86_64 tethersys library (for emulators) stays out of
// release builds; other ABIs still install and just don't reach Burrow over tethersys.
androidComponents {
    onVariants(selector().withBuildType("release")) { v ->
        v.packaging.jniLibs.excludes.add("lib/x86_64/libtethersys_ffi.so")
    }
}

kotlin {
    jvmToolchain(21)
}

// both editions' tests build and run the same Go programs, and need a lot of memory: one after the other
tasks.matching { it.name == "testNetsplineDebugUnitTest" }.configureEach { mustRunAfter("testBurrowDebugUnitTest") }

// The Android system the UI tests run on. Robolectric would download it by itself, without
// Gradle's cache and without trying again when Maven Central says "too many requests".
val androidForTests = configurations.create("androidForTests") { isTransitive = false }
val androidJars = tasks.register<Sync>("androidForTests") {
    from(androidForTests)
    into(layout.buildDirectory.dir("robolectric"))
}
tasks.withType<Test>().configureEach {
    dependsOn(androidJars)
    systemProperty("robolectric.offline", "true")
    systemProperty("robolectric.dependency.dir", layout.buildDirectory.dir("robolectric").get().asFile.absolutePath)
}

dependencies {
    implementation(project(":shared"))
    androidForTests("org.robolectric:android-all-instrumented:16-robolectric-13921718-i7") // for targetSdk 36; goes with the robolectric version
    implementation(libs.sqldelight.android)
    implementation(libs.coroutines.android)
    implementation(libs.core.ktx)
    implementation(libs.activity.compose)
    implementation(platform(libs.compose.bom))
    implementation(libs.compose.ui)
    implementation(libs.compose.ui.tooling.preview)
    implementation(libs.compose.material3)
    implementation(libs.compose.material.icons)
    implementation(libs.adaptive)
    implementation(libs.adaptive.layout)
    implementation(libs.adaptive.navigation)
    implementation(libs.adaptive.navigation.suite)
    implementation(libs.lifecycle.viewmodel.compose)
    implementation(libs.lifecycle.runtime.compose)
    implementation(libs.lifecycle.process)
    implementation(libs.work)
    implementation(libs.camera.camera2)
    implementation(libs.camera.lifecycle)
    implementation(libs.camera.view)
    implementation(libs.zxing)
    implementation(libs.window)
    implementation(libs.media3.exoplayer)
    implementation(libs.media3.ui)
    implementation(libs.coil.compose)
    implementation(libs.documentfile)
    implementation(libs.browser)
    implementation(libs.smbj)
    // tethersys (Reach from anywhere): the generated bindings call the Rust library through JNA
    implementation(libs.jna) { artifact { type = "aar" } }
    debugImplementation(libs.compose.ui.tooling)
    debugImplementation(libs.compose.ui.test.manifest)

    testImplementation(libs.junit)
    testImplementation(libs.robolectric)
    testImplementation(libs.roborazzi)
    testImplementation(libs.roborazzi.compose)
    testImplementation(libs.roborazzi.junit)
    testImplementation(libs.compose.ui.test.junit4)
    testImplementation(libs.coroutines.test)
    testImplementation(libs.sqldelight.jvm)
    testImplementation(libs.work.testing)
    testImplementation(libs.jna)

    androidTestImplementation(libs.test.runner)
    androidTestImplementation(libs.test.rules)
    androidTestImplementation(libs.test.core)
    androidTestImplementation(libs.test.ext.junit)
    androidTestImplementation(libs.coroutines.test)
}
