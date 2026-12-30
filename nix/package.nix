# The program, and each git hook as a program of its own.
{
  lib,
  buildGoModule,
  makeBinaryWrapper,
  git,
  gitleaks,
  src,
}:
let
  # nixpkgs leaves out the regex engine of gitleaks' own releases, without which a large file takes many times as long:
  # https://github.com/gitleaks/gitleaks/blob/v8.30.1/.goreleaser.yml
  fastGitleaks = gitleaks.overrideAttrs { tags = [ "gore2regex" ]; };
  path = lib.makeBinPath [
    git
    fastGitleaks
  ];
in
buildGoModule {
  pname = "cortex";
  version = lib.fileContents (src + "/VERSION");
  inherit src;
  vendorHash = null;
  env.CGO_ENABLED = 0;

  nativeBuildInputs = [ makeBinaryWrapper ];
  nativeCheckInputs = [
    git
    fastGitleaks
  ];

  postInstall = ''
    wrapProgram $out/bin/cortex --prefix PATH : ${path}
    # git runs a hook command that holds a space through sh, so each hook is a single path
    events=$($out/bin/.cortex-wrapped hook --events)
    for hook in $events; do
      makeBinaryWrapper $out/bin/.cortex-wrapped $out/libexec/cortex/$hook \
        --prefix PATH : ${path} --add-flags "hook $hook"
    done
  '';

  doInstallCheck = true;
  nativeInstallCheckInputs = [ git ];
  installCheckPhase = ''
    export HOME=$TMPDIR
    mkdir -p ~/.config/cortex
    echo "repo.format = 'sed -i s/unformatted/formatted/ a.txt'" > ~/.config/cortex/config.toml
    git init --quiet hooked
    cd hooked
    git config user.name Test
    git config user.email test@example.org
    git config hook.cortex-pre-commit.event pre-commit
    git config hook.cortex-pre-commit.command $out/libexec/cortex/pre-commit
    echo unformatted > a.txt
    git add a.txt
    git commit --quiet --message "feat: a"
    test "$(git show HEAD:a.txt)" = formatted
  '';

  meta = {
    description = "Command line tool for Claude Code sessions and their pull requests";
    mainProgram = "cortex";
  };
}
