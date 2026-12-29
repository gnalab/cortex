# The program, with its tests in the check phase and each git hook as a program of its own.
{
  lib,
  buildGoModule,
  makeBinaryWrapper,
  git,
  gitleaks,
  src,
}:
let
  path = lib.makeBinPath [
    git
    gitleaks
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
    gitleaks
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

  meta.mainProgram = "cortex";
}
