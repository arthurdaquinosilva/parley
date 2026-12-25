package main

import (
	"io"
	"strings"

	"github.com/arthurdaquinosilva/parley/internal/config"
	"github.com/arthurdaquinosilva/parley/internal/request"
	"github.com/arthurdaquinosilva/tuikit/style"
)

// runCompletion prints a shell's completion script.
func (a *app) runCompletion() int {
	script := ""
	if len(a.args) == 1 {
		script = map[string]string{"bash": bashCompletion, "zsh": zshCompletion, "fish": fishCompletion}[a.args[0]]
	}
	if script == "" {
		a.say("expected parley completion bash, zsh or fish")
		return exitUsage
	}
	io.WriteString(a.out, completion(script))
	return exitOK
}

// completion fills in the flags, which come from the same table as the
// command line, and curl's options from the parser's.
func completion(script string) string {
	var words, zsh, fish strings.Builder
	quote := strings.NewReplacer("'", "", "[", "(", "]", ")", ":", ",")
	for _, f := range flags {
		words.WriteString(" --" + f.name)
		zsh.WriteString("        '--" + f.name + "[" + quote.Replace(f.help) + "]")
		fish.WriteString("complete -c parley -l " + f.name)
		choices := map[string]string{"tab": strings.Join(config.Tabs, " "), "theme": strings.Join(style.Names(), " "), "cards": strings.Join(style.CardStyles(), " ")}[f.name]
		switch {
		case f.arg == "":
		case choices != "":
			zsh.WriteString(":" + f.name + ":(" + choices + ")")
			fish.WriteString(" -x -a '" + choices + "'")
		case strings.HasPrefix(f.arg, "FILE"):
			zsh.WriteString(":file:_files")
			fish.WriteString(" -r -F")
		default:
			zsh.WriteString(":" + strings.ToLower(f.arg) + ":")
			fish.WriteString(" -x")
		}
		zsh.WriteString("'\n")
		fish.WriteString(" -d '" + quote.Replace(f.help) + "'\n")
	}
	for _, o := range request.OptionNames() {
		words.WriteString(" " + o)
	}
	return strings.NewReplacer("@FLAGS@", strings.TrimSpace(words.String()), "@ZSH@\n", zsh.String(), "@FISH@\n", fish.String(),
		"@CURL@", strings.Join(request.OptionNames(), " "), "@COMMANDS@", strings.Join(commands, " "),
		"@TABS@", strings.Join(config.Tabs, " "), "@THEMES@", strings.Join(style.Names(), " "), "@CARDS@", strings.Join(style.CardStyles(), " ")).Replace(script)
}

// Install: eval "$(parley completion bash)" in ~/.bashrc (source <(…) does
// nothing in the bash 3.2 that macOS has).
const bashCompletion = `# bash completion for parley
_parley() {
    local cur prev cmd
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"
    cmd="${COMP_WORDS[1]}"
    case "$prev" in
        --tab) COMPREPLY=($(compgen -W "@TABS@" -- "$cur")); return ;;
        --theme) COMPREPLY=($(compgen -W "@THEMES@" -- "$cur")); return ;;
        --cards) COMPREPLY=($(compgen -W "@CARDS@" -- "$cur")); return ;;
        --config|--junit|--save|-o|--output|-T|--upload-file|--cacert|--cert|--key|--netrc-file|-c|--cookie-jar)
            COMPREPLY=($(compgen -f -- "$cur")); return ;;
    esac
    if [[ "$cur" == -* ]]; then
        COMPREPLY=($(compgen -W "@FLAGS@" -- "$cur"))
        return
    fi
    case "$cmd" in
        run|test) COMPREPLY=($(compgen -f -- "$cur")) ;;
        history) COMPREPLY=($(compgen -W "show send diff clear" -- "$cur")) ;;
        secret) COMPREPLY=($(compgen -W "set check delete" -- "$cur")) ;;
        completion) COMPREPLY=($(compgen -W "bash zsh fish" -- "$cur")) ;;
        doctor|config) ;;
        *)
            if [[ $COMP_CWORD -eq 1 ]]; then
                COMPREPLY=($(compgen -W "@COMMANDS@ curl GET POST PUT PATCH DELETE HEAD OPTIONS" -- "$cur"))
            fi ;;
    esac
}
complete -F _parley parley
`

// Install: parley completion zsh > "${fpath[1]}/_parley"
const zshCompletion = `#compdef parley
# zsh completion for parley

_parley() {
    local -a commands methods own curl
    commands=(
        'why:send a request, and explain the answer and the way there'
        'run:send a request saved in a .http file'
        'test:send the requests of .http files, and check what they expect'
        'history:past requests'
        'secret:keep the value of a variable in the keychain'
        'doctor:what parley finds here, sending nothing'
        'config:show where settings live, or create a settings file'
        'completion:print a shell completion script'
        'curl:send what a curl command says'
    )
    methods=(GET POST PUT PATCH DELETE HEAD OPTIONS)
    own=(
@ZSH@
    )
    if [[ $words[CURRENT] == -* ]]; then
        curl=(@CURL@)
        _arguments $own
        compadd -- $curl
        return
    fi
    if (( CURRENT == 2 )); then
        _describe 'command' commands
        compadd -- $methods
        return
    fi
    case $words[2] in
        run|test) _files -g '*.(http|rest)(-.)' || _files ;;
        history) (( CURRENT == 3 )) && _values 'what' show send diff clear ;;
        secret) (( CURRENT == 3 )) && _values 'what' set check delete ;;
        completion) _values 'shell' bash zsh fish ;;
        doctor|config) ;;
        *) _arguments $own '*:argument:' ;;
    esac
}

if [ "$funcstack[1]" = "_parley" ]; then
    _parley "$@"
else
    compdef _parley parley
fi
`

// Install: parley completion fish > ~/.config/fish/completions/parley.fish
const fishCompletion = `# fish completion for parley
set -l cmds @COMMANDS@
set -l first "not __fish_seen_subcommand_from $cmds"
complete -c parley -f
complete -c parley -n "$first" -a why -d 'send a request, and explain the answer'
complete -c parley -n "$first" -a run -d 'send a saved request'
complete -c parley -n "$first" -a test -d 'check what saved requests expect'
complete -c parley -n "$first" -a history -d 'past requests'
complete -c parley -n "$first" -a secret -d 'keep a value in the keychain'
complete -c parley -n "$first" -a doctor -d 'what parley finds here'
complete -c parley -n "$first" -a config -d 'show or create settings'
complete -c parley -n "$first" -a completion -d 'print a completion script'
complete -c parley -n "$first" -a 'GET POST PUT PATCH DELETE HEAD OPTIONS curl'
complete -c parley -n "__fish_seen_subcommand_from run test" -F
complete -c parley -n "__fish_seen_subcommand_from history" -a 'show send diff clear'
complete -c parley -n "__fish_seen_subcommand_from secret" -a 'set check delete'
complete -c parley -n "__fish_seen_subcommand_from completion" -a 'bash zsh fish'
complete -c parley -n "$first" -a '@CURL@'
@FISH@
`
