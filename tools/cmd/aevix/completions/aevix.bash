# Bash completion for aevix. It does not execute the CLI or read project files.
_aevix_complete() {
    local i start=1 cmd action section previous current options=''
    current=${COMP_WORDS[COMP_CWORD]}
    previous=${COMP_WORDS[COMP_CWORD-1]}
    COMPREPLY=()
    [[ ${COMP_WORDS[1]} == +* ]] && start=2
    for ((i=start; i<COMP_CWORD; i++)); do
        [[ ${COMP_WORDS[i]} == -- ]] && return 0
    done
    cmd=${COMP_WORDS[start]}
    action=${COMP_WORDS[start+1]}
    section=${COMP_WORDS[start+2]}
    if (( COMP_CWORD == start )); then
        options='new build run test check doctor clean bench pkg cache toolchain update completions --version'
    elif [[ $previous == --format && $cmd == check ]]; then
        options='json'
    elif [[ $previous == --mode && $cmd == build ]]; then
        options='debug release'
    elif [[ $previous == --stage && $cmd == build ]]; then
        options='parse sema backend opt llc link'
    elif (( COMP_CWORD == start+1 )); then
        case $cmd in
            pkg) options='init add remove list install cache pack publish search serve vendor update tree why' ;;
            cache) options='info path list clean' ;;
            toolchain) options='list which pin install use run' ;;
            update) options='--check' ;;
            completions) options='bash zsh' ;;
            build) options='-o -v --mode --stage --sos --sos-report --profile-generate --profile' ;;
            check) options='--project --format' ;;
            run) options='-v --sos --' ;;
        esac
    elif [[ $cmd == pkg && $action == cache ]] && (( COMP_CWORD == start+2 )); then
        options='info path list clean'
    else
        case "$cmd/$action/$section" in
            pkg/cache/list) options='--json' ;;
            pkg/cache/clean) options='--key --all --dry-run' ;;
            pkg/install/*) options='--locked --offline' ;;
            pkg/update/*) options='--name --dry-run' ;;
            cache/list/*) options='--json' ;;
            cache/clean/*) options='--key --all --dry-run' ;;
            toolchain/pin/*) options='--replace' ;;
            build/*) options='-o -v --mode --stage --sos --sos-report --profile-generate --profile' ;;
            check/*) options='--project --format' ;;
            run/*) options='-v --sos --' ;;
        esac
    fi
    if [[ -n $options ]]; then
        while IFS= read -r i; do COMPREPLY+=("$i"); done < <(compgen -W "$options" -- "$current")
    fi
    return 0
}
complete -o default -F _aevix_complete aevix
