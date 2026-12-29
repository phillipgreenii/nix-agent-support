# bash completion for claude-pane-status

_claude_pane_status() {
  local cur prev
  _init_completion || return

  case $prev in
  --registry-dir | --cache-dir)
    _filedir -d
    return
    ;;
  --window | --ttl | --expire)
    return
    ;;
  esac

  if [[ $cur == -* ]]; then
    mapfile -t COMPREPLY < <(compgen -W "--window --registry-dir --cache-dir --ttl --expire --help -h --version -v" -- "$cur")
  fi
}

complete -F _claude_pane_status claude-pane-status
