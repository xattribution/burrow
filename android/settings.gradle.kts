pluginManagement {
    repositories {
        google()
        // Google's copy of Maven Central, which refuses CI machines that ask too often (429)
        maven("https://maven-central.storage-download.googleapis.com/maven2")
        mavenCentral()
        gradlePluginPortal()
    }
}
dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google()
        // Google's copy of Maven Central, which refuses CI machines that ask too often (429)
        maven("https://maven-central.storage-download.googleapis.com/maven2")
        mavenCentral()
    }
}
rootProject.name = "burrow-android"
include(":shared", ":app")
