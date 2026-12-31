# Caspian's Bash prompt (▌ <host> <dir> ❯), installed by the default base image.
# Cyan accent turns red after a failed command; NO_COLOR and TERM=dumb stay plain.
# Override by unsetting PROMPT_COMMAND and setting PS1 in ~/.bashrc.
# shellcheck shell=sh
[ -n "${BASH_VERSION:-}" ] || return 0
case $- in *i*) ;; *) return 0 ;; esac

# shellcheck disable=SC2329 # invoked through PROMPT_COMMAND
_caspian_prompt() {
    _rc=$?
    if [ -n "${NO_COLOR:-}" ] || [ "${TERM:-}" = dumb ]; then
        PS1='▌ \h \w ❯ '
    else
        _c='\[\033[01;36m\]'
        [ "$_rc" -eq 0 ] || _c='\[\033[01;31m\]'
        PS1="${_c}▌\[\033[00m\] \[\033[01;36m\]\h\[\033[00m\] \[\033[01;34m\]\w\[\033[00m\] ${_c}❯\[\033[00m\] "
    fi
    return "$_rc"
}
PROMPT_COMMAND=_caspian_prompt
