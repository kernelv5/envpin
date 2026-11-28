# ep shell hook (zsh) - defines the `ep` function.
# Add to ~/.zshrc:   eval "$(ep shell init zsh)"
#
# `ep load`, `unload`, `security` and `secret load|unload` run the real binary with
# ENVPIN_HOOK set for that one child process. The binary prints shell code on stdout; it is
# captured in memory (never a temp file) and evaluated only when the binary exits 0.
# Every other command goes straight to the binary.

__envpin_hooked() {
  emulate -L zsh
  local __et_skip=0 __et_n=0 __et_cmd='' __et_sub='' __et_a=''
  for __et_a in "$@"; do
    if [ "$__et_skip" = 1 ]; then
      __et_skip=0
      continue
    fi
    case "$__et_a" in
      --) break ;;
      -h|--help) return 1 ;;
      -w|--workspace) __et_skip=1 ;;
      -*) ;;
      *)
        __et_n=$((__et_n + 1))
        if [ "$__et_n" = 1 ]; then
          __et_cmd=$__et_a
        elif [ "$__et_n" = 2 ]; then
          __et_sub=$__et_a
        fi
        ;;
    esac
  done
  case "$__et_cmd" in
    load|unload|security) return 0 ;;
    secret|secrets)
      case "$__et_sub" in
        load|unload) return 0 ;;
      esac
      ;;
  esac
  return 1
}

ep() {
  emulate -L zsh
  if __envpin_hooked "$@"; then
    local __et_out='' __et_rc=0 __et_vars=''
    # Names (never values) of every shell variable, so load can skip the ones you did not export.
    __et_vars="${(kj:,:)parameters}"
    __et_out=$(ENVPIN_HOOK=zsh ENVPIN_SHELLVARS="$__et_vars" command ep "$@") || __et_rc=$?
    if [ "$__et_rc" -eq 0 ] && [ -n "$__et_out" ]; then
      eval "$__et_out"
    fi
    return "$__et_rc"
  fi
  command ep "$@"
}