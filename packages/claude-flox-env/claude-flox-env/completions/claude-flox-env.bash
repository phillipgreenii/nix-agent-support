# bash completion for claude-flox-env

_claude_flox_env() {
  local cur
  _init_completion || return

  if [[ $cur == -* ]]; then
    mapfile -t COMPREPLY < <(compgen -W "--help -h --version -v" -- "$cur")
  else
    _filedir -d
  fi
}

complete -F _claude_flox_env claude-flox-env
