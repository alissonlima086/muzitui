{
  description = "MuziTUI local terminal music player";

  inputs.nixpkgs.url = "github:nixos/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      lib = nixpkgs.lib;
      supportedSystems = [ "x86_64-linux" "aarch64-linux" ];
      forAllSystems = lib.genAttrs supportedSystems;
      pkgsFor = system: import nixpkgs { inherit system; };
      release = builtins.fromJSON (builtins.readFile ./nix/release.json);
      releaseArch = {
        x86_64-linux = "amd64";
        aarch64-linux = "arm64";
      };

      packageMeta = {
        description = "Local terminal music player powered by mpv";
        license = lib.licenses.mit;
        mainProgram = "muzitui";
        platforms = supportedSystems;
      };

      wrapMuzitui = pkgs: ''
        wrapProgram $out/bin/muzitui \
          --suffix PATH : ${lib.makeBinPath [ pkgs.mpv ]}
      '';

      sourcePackageFor = system:
        let
          pkgs = pkgsFor system;
          version = "unstable-${self.lastModifiedDate or "unknown"}";
        in pkgs.buildGoModule {
          pname = "muzitui";
          inherit version;
          src = self;
          vendorHash = "sha256-cVLONSGYHu9lefU7B1WWEkcjssTGt4AzMy4zr2QfYkA=";
          subPackages = [ "cmd/muzitui" ];
          nativeBuildInputs = [ pkgs.makeWrapper ];
          ldflags = [
            "-s"
            "-w"
            "-X main.Version=${version}"
            "-X main.Commit=${self.shortRev or self.dirtyShortRev or "nix"}"
            "-X main.BuildDate=nix"
          ];
          postInstall = ''
            ${wrapMuzitui pkgs}
            install -Dm644 -t "$out/share/licenses/muzitui" LICENSE THIRD_PARTY_NOTICES
          '';
          meta = packageMeta;
        };

      releasePackageFor = system:
        let
          pkgs = pkgsFor system;
          archive = "muzitui_${release.version}_linux_${releaseArch.${system}}.tar.gz";
        in pkgs.stdenvNoCC.mkDerivation {
          pname = "muzitui";
          inherit (release) version;
          src = pkgs.fetchurl {
            url = "https://github.com/alissonlima086/muzitui/releases/download/v${release.version}/${archive}";
            hash = release.hashes.${system};
          };
          nativeBuildInputs = [ pkgs.makeWrapper ];
          dontUnpack = true;
          dontBuild = true;
          installPhase = ''
            runHook preInstall
            tar -xzf "$src" muzitui LICENSE THIRD_PARTY_NOTICES
            install -Dm755 muzitui "$out/bin/muzitui"
            install -Dm644 -t "$out/share/licenses/muzitui" LICENSE THIRD_PARTY_NOTICES
            runHook postInstall
          '';
          postFixup = wrapMuzitui pkgs;
          meta = packageMeta;
        };

      packageFor = system:
        if release.version == null then sourcePackageFor system else releasePackageFor system;

      nixosModule = { config, lib, pkgs, ... }:
        let cfg = config.programs.muzitui;
        in {
          options.programs.muzitui = {
            enable = lib.mkEnableOption "MuziTUI terminal music player";
            package = lib.mkOption {
              type = lib.types.package;
              default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
              description = "MuziTUI package to install system-wide.";
            };
          };

          config = lib.mkIf cfg.enable {
            environment.systemPackages = [ cfg.package pkgs.kitty ];
          };
        };
    in {
      packages = forAllSystems (system: {
        default = packageFor system;
        muzitui = packageFor system;
        from-source = sourcePackageFor system;
      });

      apps = forAllSystems (system: {
        default = {
          type = "app";
          program = "${self.packages.${system}.default}/bin/muzitui";
          meta.description = "Run MuziTUI";
        };
      });

      checks = forAllSystems (system:
        let
          pkgs = pkgsFor system;
          evaluated = lib.nixosSystem {
            inherit system;
            modules = [
              nixosModule
              {
                programs.muzitui.enable = true;
                system.stateVersion = "24.11";
              }
            ];
          };
        in {
          package = self.packages.${system}.default;
          nixos-module = pkgs.writeText "muzitui-nixos-module-check"
            "${evaluated.config.programs.muzitui.package}/bin/muzitui";
        });

      nixosModules.default = nixosModule;
      nixosModules.muzitui = nixosModule;

      devShells = forAllSystems (system:
        let pkgs = pkgsFor system;
        in {
          default = pkgs.mkShell {
            packages = with pkgs; [ gh go gopls mpv sqlite ];
          };
        });
    };
}
