{
  description = "immich-social-view: timeline of tweet-like posts built from Immich assets";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAll = f: nixpkgs.lib.genAttrs systems (s: f nixpkgs.legacyPackages.${s});
    in {
      devShells = forAll (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go
            gopls
            nodejs_24
            pnpm
            sqlite
            gnumake
            curl
            jq
          ];
          # modernc.org/sqlite is pure Go; no cgo toolchain needed.
          CGO_ENABLED = "0";
        };
      });
    };
}
