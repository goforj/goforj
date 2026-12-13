_forj() {
    local line="${COMP_LINE:0:COMP_POINT}" word candidate
    local -a args
    COMPREPLY=()
    # Read words without evaluating the command line. Keep namespace colons intact.
    read -r -a args <<< "$line"
    [[ $line == *[[:space:]] ]] && args+=("")
    word=${args[${#args[@]}-1]}
    while IFS= read -r candidate; do
        if [[ $COMP_WORDBREAKS == *=* && $word == -*=* ]]; then
            candidate=${candidate#*=}
        elif [[ $COMP_WORDBREAKS == *:* && $word == *:* ]]; then
            candidate=${candidate#"${word%:*}:"}
        fi
        COMPREPLY+=("$candidate")
    done < <(command forj __complete "${args[@]:1}")
}
complete -F _forj forj
