# syntax=docker/dockerfile:1
#
# RAK's Android service (docs/plans/android-app.md). The build's context is
# android/. The image holds JDK 17, the Android SDK's platform and build tools the
# Play Store's target API needs, Gradle, rsvg-convert, and Gradle's cache filled by
# building the app project once: a request's build runs Gradle --offline.

ARG JDK_IMAGE=eclipse-temurin:17.0.21.1_2-jdk-noble

FROM golang:1.26.11-alpine AS build
WORKDIR /src
COPY . .
# The standard library alone: nothing to download.
RUN GOWORK=off CGO_ENABLED=0 GOOS=linux go test ./... \
 && GOWORK=off CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/android .

# The SDK. Its command-line tools install the platform and build tools and are not
# kept; neither is what a build never reads: the platform's layoutlib data, skins
# and stub sources, renderscript and the linkers.
FROM ${JDK_IMAGE} AS sdk
ARG CMDLINE_TOOLS=commandlinetools-linux-16111833_latest.zip
ARG CMDLINE_TOOLS_SHA1=e025545c62a8e64c7559119566a569fb1dec5f60
ENV ANDROID_HOME=/opt/android-sdk
RUN apt-get update \
 && apt-get install -y --no-install-recommends unzip \
 && rm -rf /var/lib/apt/lists/*
RUN set -eux; \
    curl -fsSL -o /tmp/tools.zip "https://dl.google.com/android/repository/${CMDLINE_TOOLS}"; \
    echo "${CMDLINE_TOOLS_SHA1}  /tmp/tools.zip" | sha1sum -c -; \
    mkdir -p "$ANDROID_HOME/cmdline-tools"; \
    unzip -q /tmp/tools.zip -d "$ANDROID_HOME/cmdline-tools"; \
    mv "$ANDROID_HOME/cmdline-tools/cmdline-tools" "$ANDROID_HOME/cmdline-tools/latest"; \
    rm /tmp/tools.zip
RUN set -eux; \
    sdkmanager="$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager --sdk_root=$ANDROID_HOME"; \
    yes | $sdkmanager --licenses > /dev/null; \
    $sdkmanager --install "platforms;android-36" "build-tools;36.0.0"; \
    test -f "$ANDROID_HOME/licenses/android-sdk-license"; \
    rm -rf "$ANDROID_HOME/cmdline-tools" \
      "$ANDROID_HOME/platforms/android-36/data" "$ANDROID_HOME/platforms/android-36/skins" \
      "$ANDROID_HOME/platforms/android-36/templates" "$ANDROID_HOME/platforms/android-36/android-stubs-src.jar" \
      "$ANDROID_HOME/build-tools/36.0.0/renderscript" "$ANDROID_HOME/build-tools/36.0.0/lld-bin"

# Gradle, a pinned distribution: the project has no wrapper.
FROM ${JDK_IMAGE} AS gradle
ARG GRADLE_VERSION=9.9.3
ARG GRADLE_SHA256=4f2135b741f272acc88c168a52202a0a63fceee0cd61ee753da79694cd2b1e4b
RUN apt-get update \
 && apt-get install -y --no-install-recommends unzip \
 && rm -rf /var/lib/apt/lists/*
RUN set -eux; \
    curl -fsSL -o /tmp/gradle.zip "https://services.gradle.org/distributions/gradle-${GRADLE_VERSION}-bin.zip"; \
    echo "${GRADLE_SHA256}  /tmp/gradle.zip" | sha256sum -c -; \
    unzip -q /tmp/gradle.zip -d /opt; \
    mv "/opt/gradle-${GRADLE_VERSION}" /opt/gradle; \
    rm /tmp/gradle.zip

FROM ${JDK_IMAGE}
# rsvg-convert draws the icons; DejaVu and the Lohit fonts write an icon's letter,
# Latin or one of India's scripts. A user and group that are not root.
RUN apt-get update \
 && apt-get install -y --no-install-recommends librsvg2-bin fonts-dejavu-core \
      fonts-lohit-deva fonts-lohit-gujr fonts-lohit-beng-bengali fonts-lohit-guru fonts-lohit-knda \
      fonts-lohit-mlym fonts-lohit-orya fonts-lohit-taml fonts-lohit-telu \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --system --gid 65532 rak \
 && useradd --system --uid 65532 --gid rak --home-dir /home/rak --create-home --shell /usr/sbin/nologin rak
COPY --from=sdk /opt/android-sdk /opt/android-sdk
COPY --from=gradle /opt/gradle /opt/gradle
COPY --from=build /out/android /app/android
# GRADLE_OPTS is the project's org.gradle.jvmargs: with --no-daemon, Gradle
# builds in its own JVM where that JVM was started with the settings the
# build asks for, and forks a second, single-use one where it was not. A
# second JVM's start is seconds of a build on a node with little CPU.
ENV ANDROID_HOME=/opt/android-sdk \
    GRADLE=/opt/gradle/bin/gradle \
    GRADLE_USER_HOME=/home/rak/.gradle \
    GRADLE_OPTS="-Xmx1536m -XX:MaxMetaspaceSize=512m -XX:+UseParallelGC -Dfile.encoding=UTF-8" \
    PATH=/opt/gradle/bin:$PATH
# Numeric, so a pod's runAsNonRoot can tell.
USER 65532:65532
WORKDIR /home/rak
# Builds the project online (Gradle fetches every dependency into its cache) and
# then offline, which the image is refused without.
RUN /app/android warm
EXPOSE 8080
CMD ["/app/android"]
