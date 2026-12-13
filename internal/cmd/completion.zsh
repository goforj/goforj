_forj() {
    local -a candidates
    candidates=("${(@f)$(command forj __complete "${(@)words[2,CURRENT-1]}" "$PREFIX")}")
    [[ -n $candidates[1] ]] && compadd -- "${candidates[@]}"
}
compdef _forj forj
