{
  description = "Command line tool for Claude Code sessions and their pull requests";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    standard = {
      url = "github:gnalab/.github";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
      standard,
    }:
    standard.lib.mkRepo {
      inherit self;
      kind = "project";
      public = true;

      package = system: nixpkgs.legacyPackages.${system}.callPackage ./nix/package.nix { src = self; };

      format =
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        pkgs.nixfmt-tree.override {
          settings = {
            excludes = [ "vendor/*" ];
            formatter.gofmt = {
              command = "gofmt";
              options = [ "-w" ];
              includes = [ "*.go" ];
            };
          };
          runtimeInputs = [ pkgs.go ];
        };

      # github.com/gnalab/.github#mkrepo
    };
}
