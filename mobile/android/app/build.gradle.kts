plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

android {
    namespace = "com.plaureano.cardmaster.local"
    compileSdk = 36
    buildToolsVersion = "35.0.0"

    defaultConfig {
        applicationId = "com.plaureano.cardmaster.local"
        minSdk = 24
        targetSdk = 35
        versionCode = 2
        versionName = "1.0.2"
    }

    val signingValues = listOf(
        "CM_ANDROID_KEYSTORE_PATH", "CM_ANDROID_KEYSTORE_PASSWORD",
        "CM_ANDROID_KEY_ALIAS", "CM_ANDROID_KEY_PASSWORD"
    ).map { System.getenv(it).orEmpty() }
    require(signingValues.all { it.isEmpty() } || signingValues.all { it.isNotEmpty() }) {
        "Android release signing requires all four CM_ANDROID signing variables"
    }
    if (signingValues.all { it.isNotEmpty() }) {
        val releaseSigning = signingConfigs.create("localRelease") {
            storeFile = file(signingValues[0])
            storePassword = signingValues[1]
            keyAlias = signingValues[2]
            keyPassword = signingValues[3]
        }
        buildTypes.getByName("release").signingConfig = releaseSigning
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    kotlinOptions {
        jvmTarget = "17"
    }
}

dependencies {
    implementation(files("libs/localengine.aar"))
    testImplementation("junit:junit:4.13.2")
}
