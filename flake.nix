{
  description = "Development environment for I2P Portal App";

  inputs = {
    nixpkgs.url = "github:Nixos/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = import nixpkgs {
          inherit system;
          config = {
            allowUnfree = true;
            android_sdk.accept_license = true;
          };
        };
        androidSdk = pkgs.androidenv.composeAndroidPackages {
          buildToolsVersions = [ "34.0.0" "35.0.0" ];
          platformVersions = [ "34" "35" ];
          abiVersions = [ "armeabi-v7a" "arm64-v8a" "x86_64" ];
          includeNDK = true;
          ndkVersions = [ "26.1.10909125" ];
          useGoogleAPIs = true;
          useGoogleTVAddOns = false;
          includeEmulator = true;
          includeSystemImages = true;
          systemImageTypes = [ "google_apis" "google_apis_playstore" ];
        };
      in
      {
        devShells.default = pkgs.mkShell {
          buildInputs = with pkgs; [
          # fyne
          # gemini-cli
            go
            libx11
            libxcursor
            libxi
            libxinerama
            libxrandr
            libxxf86vm
            pkg-config
            jdk17
            androidSdk.androidsdk
            nodejs_24
            vscode
          ];
          shellHook = ''
            # Local npm prefix to avoid sudo
            export NPM_CONFIG_PREFIX="$PWD/.npm-global"
            export PATH="$NPM_CONFIG_PREFIX/bin:$PATH"

            # Android Environment
            export ANDROID_HOME="${androidSdk.androidsdk}/libexec/android-sdk"
            export ANDROID_SDK_ROOT="${androidSdk.androidsdk}/libexec/android-sdk"
            export ANDROID_NDK_HOME="$ANDROID_HOME/ndk/26.1.10909125"
            export ANDROID_AVD_HOME="$HOME/.config/.android/avd"
            export JAVA_HOME="${pkgs.jdk17.home}"

            # Check if gemini-cli is installed
            if ! command -v gemini &> /dev/null; then
              echo "Installing Gemini CLI into local prefix..."
              npm install -g @google/gemini-cli
            fi
          '';
        };
      }
    );
}
