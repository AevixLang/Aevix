#compdef aevix
# Zsh completion for aevix. It never executes aevix or decodes project files.
_aevix() {
    local -i start=2 i
    local cmd action section previous
    local -a opts
    [[ ${words[2]} == +* ]] && start=3
    for ((i=start; i<CURRENT; i++)); do
        if [[ ${words[i]} == -- ]]; then _files; return; fi
    done
    cmd=${words[start]}
    action=${words[start+1]}
    section=${words[start+2]}
    previous=${words[CURRENT-1]}
    if (( CURRENT == start )); then
        opts=(new build run test check doctor clean bench pkg cache toolchain update completions --version)
    elif [[ $previous == --format && $cmd == check ]]; then
        opts=(json)
    elif [[ $previous == --mode && $cmd == build ]]; then
        opts=(debug release)
    elif [[ $previous == --stage && $cmd == build ]]; then
        opts=(parse sema backend opt llc link)
    elif (( CURRENT == start+1 )); then
        case $cmd in
            pkg) opts=(init add remove list install cache pack publish search serve vendor update tree why) ;;
            cache) opts=(info path list clean) ;;
            toolchain) opts=(list which pin install use run) ;;
            update) opts=(--check) ;;
            completions) opts=(bash zsh) ;;
            build) opts=(-o -v --mode --stage --sos --sos-report --profile-generate --profile) ;;
            check) opts=(--project --format) ;;
            run) opts=(-v --sos --) ;;
        esac
    elif [[ $cmd == pkg && $action == cache ]] && (( CURRENT == start+2 )); then
        opts=(info path list clean)
    else
        case "$cmd/$action/$section" in
            pkg/cache/list) opts=(--json) ;;
            pkg/cache/clean) opts=(--key --all --dry-run) ;;
            pkg/install/*) opts=(--locked --offline) ;;
            pkg/update/*) opts=(--name --dry-run) ;;
            cache/list/*) opts=(--json) ;;
            cache/clean/*) opts=(--key --all --dry-run) ;;
            toolchain/pin/*) opts=(--replace) ;;
            build/*) opts=(-o -v --mode --stage --sos --sos-report --profile-generate --profile) ;;
            check/*) opts=(--project --format) ;;
            run/*) opts=(-v --sos --) ;;
        esac
    fi
    (( ${#opts} )) && compadd -- "${opts[@]}"
    case $cmd in build|check|run)
        case $previous in --format|--mode|--stage) ;; *) _files ;; esac
    esac
}
_aevix "$@"
