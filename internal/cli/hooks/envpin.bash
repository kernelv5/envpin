# ep shell hook (bash) - defines the `ep` function.
# Add to ~/.bashrc:   eval "$(ep shell init bash)"
#
# `ep load`, `unload`, `security` and `secret load|unload` run the real binary with
# ENVPIN_HOOK set for that one child process. The binary prints shell code on stdout; it is
# captured in memory (never a temp file) and evaluated only when the binary exits 0.
# Every other command goes straight to the binary.

__envpin_hooked() {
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
  if __envpin_hooked "$@"; then
    local __ep_out='' __ep_rc=0 __ep_vars=''
    # Names (never values) of every shell variable, so load can skip the ones you did not export.
    __ep_vars=$(compgen -v 2>/dev/null) || __ep_vars=''
    __ep_out=$(ENVPIN_HOOK=bash ENVPIN_SHELLVARS="$__ep_vars" command ep "$@") || __ep_rc=$?
    if [ "$__ep_rc" -eq 0 ] && [ -n "$__ep_out" ]; then
      eval "$__ep_out"
      # In a subshell (bash runs every part of a pipeline in one, e.g. `echo y | ep
      # security off`) the change dies with the subshell, so say so instead of looking done.
      if [ "${BASHPID:-$$}" != "$$" ]; then
        printf '%s\n' 'envpin: warning: this ran in a subshell (pipeline or $(...)), so the change did not reach your terminal. Run it directly; use --yes or `<<< y` to answer a prompt.' >&2
      fi
    fi
    return "$__ep_rc"
  fi
  command ep "$@"
}