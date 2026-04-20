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
            androidSdk.androidsdk
            claude-code
          # fyne
            gh
            go
            gradle
            jdk17
            libglvnd
            libx11
            libxcb
            libxcursor
            libxi
            libxinerama
            libxkbcommon
            libxrandr
            libxxf86vm
            mesa
            pkg-config
            vscode
            vulkan-headers
            vulkan-loader
            wayland
            wayland-protocols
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

            # OpenGL / Skiko (Compose Desktop) — NixOS doesn't put libGL on the
            # default library path, so set it explicitly from the mesa package.
            export LD_LIBRARY_PATH="${pkgs.mesa}/lib:${pkgs.libglvnd}/lib:${pkgs.vulkan-loader}/lib:$LD_LIBRARY_PATH"

            # Personal environment for Claude Code
            export CLAUDE_CONFIG_DIR=~/.claude-personal

            # Prompt
            export PS1="\[\e[1;32m\][nix-shell:\w]$\[\e[m\] "
          '';
        };
      }
    );
}
