# ep shell hook (zsh) - defines the `ep` function.
# Add to ~/.zshrc:   eval "$(ep shell init zsh)"
#
# `ep load`, `unload`, `security` and `secret load|unload` run the real binary with
# ENVPIN_HOOK set for that one child process. The binary prints shell code on stdout; it is
# captured in memory (never a temp file) and evaluated only when the binary exits 0.
# Every other command goes straight to the binary.

__envpin_hooked() {
  emulate -L zsh
  local __ep_skip=0 __ep_n=0 __ep_cmd='' __ep_sub='' __ep_a=''
  for __ep_a in "$@"; do
    if [ "$__ep_skip" = 1 ]; then
      __ep_skip=0
      continue
    fi
    case "$__ep_a" in
      --) break ;;
      -h|--help) return 1 ;;
      -w|--workspace) __ep_skip=1 ;;
      -*) ;;
      *)
        __ep_n=$((__ep_n + 1))
        if [ "$__ep_n" = 1 ]; then
          __ep_cmd=$__ep_a
        elif [ "$__ep_n" = 2 ]; then
          __ep_sub=$__ep_a
        fi
        ;;
    esac
  done
  case "$__ep_cmd" in
    load|unload|security) return 0 ;;
    secret)
      case "$__ep_sub" in
        load|unload) return 0 ;;
      esac
      ;;
  esac
  return 1
}

ep() {
  emulate -L zsh
  if __envpin_hooked "$@"; then
    local __ep_out='' __ep_rc=0 __ep_vars=''
    # Names (never values) of every shell variable, so load can skip the ones you did not export.
    __ep_vars="${(kj:,:)parameters}"
    __ep_out=$(ENVPIN_HOOK=zsh ENVPIN_SHELLVARS="$__ep_vars" command ep "$@") || __ep_rc=$?
    if [ "$__ep_rc" -eq 0 ] && [ -n "$__ep_out" ]; then
      eval "$__ep_out"
    fi
    return "$__ep_rc"
  fi
  command ep "$@"
}