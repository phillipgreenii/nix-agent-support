# bash completion for bd-reconcile-types

_bd_reconcile_types() {
  local cur prev
  _init_completion || return

  case $prev in
  --bd-dir)
    _filedir -d
    return
    ;;
  --bd)
    _filedir
    return
    ;;
  --type)
    return
    ;;
  esac

  if [[ $cur == -* ]]; then
    mapfile -t COMPREPLY < <(compgen -W "--bd-dir --type --bd --help -h --version -v" -- "$cur")
  fi
}

complete -F _bd_reconcile_types bd-reconcile-types
