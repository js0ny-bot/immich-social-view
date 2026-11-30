{
  description = "immich-social-view development environment";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { nixpkgs, ... }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "aarch64-darwin"
      ];
      forAllSystems = nixpkgs.lib.genAttrs systems;
    in
    {
      devShells = forAllSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.mkShell {
            packages = with pkgs; [
              go
              gopls
              nodejs_24
              pnpm
              gnumake
              sqlite
              curl
              jq
            ];
            # The project is pure Go (modernc.org/sqlite); keep builds cgo-free.
            CGO_ENABLED = "0";
          };
        }
      );
    };
}
