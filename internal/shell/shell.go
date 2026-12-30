// SPDX-License-Identifier: GPL-3.0-or-later

// Package shell generates the shell integration: the wrapper function that users load
// from their shell config, and the code it evaluates after a switch.
//
// The wrapper evaluates kubewarp's stdout, so stdout carries nothing but that code. Menus
// draw on the terminal and messages go to stderr.
package shell

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nfp007/kubewarp/internal/palette"
)

// DefaultFn is the default name of the switch function.
const DefaultFn = "kw"

// Supported shells.
var Shells = []string{"fish", "bash", "zsh"}

// Supported reports whether sh is a supported shell.
func Supported(sh string) bool { return slices.Contains(Shells, sh) }

// Options configure the integration printed by Init.
type Options struct {
	Fn        string // name of the switch function (DefaultFn)
	NonePath  string // placeholder kubeconfig for "no cluster selected"
	StatusDir string // status cache; `oc login/logout` drops the selected cluster's entry
	// Guard defines oc and kubectl functions that refuse to run while no cluster is
	// selected (help, also as --help or -h, completion, `version --client` and an
	// explicit --kubeconfig stay allowed).
	Guard bool
	// Completion is kubewarp's own completion script for the shell (may be empty).
	Completion string
	// Prompt adds the selected cluster to the user's prompt: PromptPlain or PromptArrow
	// ("" or PromptNone: no hook). PromptRight adds the context on the right (fish, zsh).
	Prompt      string
	PromptRight bool
}

// Init returns the code that `kubewarp init <sh>` prints: the wrapper function, its
// completion, the optional oc/kubectl guard, and the default for new shells (no cluster
// selected unless inherited from a parent shell that had one).
func Init(sh string, o Options) (string, error) {
	var b strings.Builder
	switch sh {
	case "fish":
		fmt.Fprintf(&b, `function %[1]s --description 'kubewarp: switch kube config'
    KUBEWARP_FN=%[1]s command kubewarp shell fish $argv | source
    return $pipestatus[1]
end
complete -c %[1]s -e
complete -c %[1]s -f -n '__fish_is_first_arg' -a '(command kubewarp shell complete 1 2>/dev/null)'
complete -c %[1]s -F -n '__fish_seen_subcommand_from import export'
complete -c %[1]s -f -n '__fish_seen_subcommand_from sync; and not __fish_seen_subcommand_from add; and not __fish_is_first_arg' -a '(command kubewarp shell complete sync (commandline -opc)[3..-1] 2>/dev/null)'
complete -c %[1]s -F -n '__fish_seen_subcommand_from sync; and __fish_seen_subcommand_from add'
complete -c %[1]s -f -n '__fish_seen_subcommand_from login list ls; and not __fish_seen_subcommand_from sync clone' -a '(command kubewarp shell complete 2 2>/dev/null)'
complete -c %[1]s -f -n '__fish_seen_subcommand_from update; and test (count (commandline -opc)) -eq 2' -a '(command kubewarp shell complete update 2>/dev/null)'
complete -c %[1]s -f -n '__fish_seen_subcommand_from clone; and test (count (commandline -opc)) -eq 2' -a '(command kubewarp shell complete 2 2>/dev/null)'
if not set -q KUBEWARP_CLUSTER
    set -gx KUBECONFIG %[2]s
end
`, o.Fn, fishQuote(o.NonePath))
		if o.Guard {
			fmt.Fprintf(&b, `function __kubewarp_guard --description 'kubewarp: run oc/kubectl only with a cluster selected'
    set -l bin $argv[1]
    set -l args $argv[2..-1]
    set -l explicit (string match -r -- '^--kubeconfig(=|$)' $args)
    set -l help
    for a in $args
        switch $a
            case --
                break
            case -h --help
                set help 1
        end
    end
    if test -z "$explicit$help"; and test -z "$KUBEWARP_CLUSTER"; and test "$KUBECONFIG" = %[2]s
        switch "$args[1]"
            case '' help completion __complete __completeNoDesc
            case version
                if not string match -q -r -- '^--client(=|$)' $args
                    __kubewarp_refuse $bin
                    return 1
                end
            case '*'
                __kubewarp_refuse $bin
                return 1
        end
    end
    command $bin $args
    set -l rc $status
    # oc login/logout changes the token: the cached status of the cluster is stale.
    if test $bin = oc; and test -z "$explicit"; and test -n "$KUBEWARP_CLUSTER"; and contains -- "$args[1]" login logout
        command rm -f %[3]s/$KUBEWARP_CLUSTER.json
    end
    return $rc
end
function __kubewarp_refuse
    set_color brred
    echo "$argv[1]: no cluster selected; run %[1]s" >&2
    set_color normal
end
function oc --wraps oc --description 'oc, blocked until a cluster is selected (kubewarp)'
    __kubewarp_guard oc $argv
end
function kubectl --wraps kubectl --description 'kubectl, blocked until a cluster is selected (kubewarp)'
    __kubewarp_guard kubectl $argv
end
`, o.Fn, fishQuote(o.NonePath), fishQuote(o.StatusDir))
		}
		b.WriteString(promptHook(sh, o))
	case "bash", "zsh":
		// "function name", not "name()": there an alias of that name would be expanded,
		// which breaks the definition. An alias of the switch function would hide it.
		fmt.Fprintf(&b, `unalias %[1]s 2>/dev/null
function %[1]s {
  local __kw_code __kw_rc
  __kw_code="$(KUBEWARP_FN=%[1]s command kubewarp shell %[3]s "$@")"
  __kw_rc=$?
  [ -n "$__kw_code" ] && eval "$__kw_code"
  return $__kw_rc
}
if [ -z "${KUBEWARP_CLUSTER+set}" ]; then
  export KUBECONFIG=%[2]s
fi
`, o.Fn, posixQuote(o.NonePath), sh)
		if sh == "bash" {
			fmt.Fprintf(&b, `__kubewarp_complete_%[1]s() {
  local pos=$COMP_CWORD
  local -a args
  args=("$pos")
  if [ "$pos" -ge 2 ] && [ "${COMP_WORDS[1]}" = sync ]; then
    args=(sync "${COMP_WORDS[@]:2:$((pos - 2))}")
  else
    case "$pos,${COMP_WORDS[1]}" in
      1,*|2,login|2,clone) ;;
      2,update) args=(update) ;;
      *,list|*,ls) args=(2) ;;
      *) return 0 ;;
    esac
  fi
  # No candidates (import, export, sync add): bash completes file names, see "-o default".
  # Not compgen -W: it would run code in the words.
  local cur="${COMP_WORDS[COMP_CWORD]}" word rest
  COMPREPLY=()
  while IFS=$'\t' read -r word rest; do
    [ -n "$word" ] && [ "${word:0:${#cur}}" = "$cur" ] && COMPREPLY+=("$word")
  done <<<"$(command kubewarp shell complete "${args[@]}" 2>/dev/null)"
}
complete -o default -F __kubewarp_complete_%[1]s %[1]s
`, o.Fn)
		} else {
			fmt.Fprintf(&b, `__kubewarp_complete_%[1]s() {
  local -a items
  if (( CURRENT == 3 )) && [[ $words[2] == (import|export) ]]; then
    _files
    return
  fi
  if (( CURRENT == 4 )) && [[ $words[2] == sync && $words[3] == add ]]; then
    _files
    return
  fi
  if (( CURRENT >= 3 )) && [[ $words[2] == sync ]]; then
    items=("${(@f)$(command kubewarp shell complete sync "${(@)words[3,CURRENT-1]}" --zsh 2>/dev/null)}")
  elif (( CURRENT == 2 )); then
    items=("${(@f)$(command kubewarp shell complete 1 --zsh 2>/dev/null)}")
  elif (( CURRENT == 3 )) && [[ $words[2] == update ]]; then
    items=("${(@f)$(command kubewarp shell complete update --zsh 2>/dev/null)}")
  elif [[ $words[2] == (list|ls) || ( $CURRENT == 3 && $words[2] == (login|clone) ) ]]; then
    items=("${(@f)$(command kubewarp shell complete 2 --zsh 2>/dev/null)}")
  fi
  (( ${#items} )) && _describe 'cluster' items
}
(( $+functions[compdef] )) && compdef __kubewarp_complete_%[1]s %[1]s
`, o.Fn)
		}
		if o.Guard {
			fmt.Fprintf(&b, `__kubewarp_guard() {
  local bin=$1 explicit= help= a
  shift
  for a in "$@"; do
    case "$a" in --) break ;; -h|--help) help=1 ;; esac
  done
  for a in "$@"; do
    case "$a" in --kubeconfig|--kubeconfig=*) explicit=1 ;; esac
  done
  if [ -z "$explicit$help" ] && [ -z "${KUBEWARP_CLUSTER:-}" ] && [ "${KUBECONFIG:-}" = %[2]s ]; then
    case "${1:-}" in
      ''|help|completion|__complete|__completeNoDesc) ;;
      version)
        case " $* " in *" --client "*|*" --client="*) ;; *) printf '%%s: no cluster selected; run %[1]s\n' "$bin" >&2; return 1 ;; esac ;;
      *) printf '%%s: no cluster selected; run %[1]s\n' "$bin" >&2; return 1 ;;
    esac
  fi
  command "$bin" "$@"
  local rc=$?
  # oc login/logout changes the token: the cached status of the cluster is stale.
  if [ "$bin" = oc ] && [ -z "$explicit" ] && [ -n "${KUBEWARP_CLUSTER:-}" ]; then
    case "${1:-}" in login|logout) command rm -f %[3]s/"$KUBEWARP_CLUSTER".json ;; esac
  fi
  return $rc
}
function oc { __kubewarp_guard oc "$@"; }
function kubectl { __kubewarp_guard kubectl "$@"; }
`, o.Fn, posixQuote(o.NonePath), posixQuote(o.StatusDir))
		}
		b.WriteString(promptHook(sh, o))
		if sh == "zsh" && o.Completion != "" {
			// compdef exists only after compinit; without it the script would fail.
			b.WriteString("if (( $+functions[compdef] )); then\n" + o.Completion + "\nfi\n")
			return b.String(), nil
		}
	default:
		return "", fmt.Errorf("unsupported shell %q (one of %s)", sh, strings.Join(Shells, ", "))
	}
	b.WriteString(o.Completion)
	return b.String(), nil
}

// Select returns the code that selects a cluster: KUBECONFIG and KUBEWARP_CLUSTER.
func Select(sh, kubeconfig, cluster string) string {
	if sh == "fish" {
		return fmt.Sprintf("set -gx KUBECONFIG %s; set -gx KUBEWARP_CLUSTER %s\n", fishQuote(kubeconfig), fishQuote(cluster))
	}
	return fmt.Sprintf("export KUBECONFIG=%s KUBEWARP_CLUSTER=%s\n", posixQuote(kubeconfig), posixQuote(cluster))
}

// Unselect returns the code that selects no cluster: KUBECONFIG points at the placeholder
// and KUBEWARP_CLUSTER is empty, so new child shells do not reset it, but prompts show
// nothing.
func Unselect(sh, nonePath string) string {
	if sh == "fish" {
		return fmt.Sprintf("set -gx KUBECONFIG %s; set -gx KUBEWARP_CLUSTER ''\n", fishQuote(nonePath))
	}
	return fmt.Sprintf("export KUBECONFIG=%s KUBEWARP_CLUSTER=''\n", posixQuote(nonePath))
}

// Colorize wraps text in the bold cluster colour, with the markers the shell's prompt
// needs to know the escape codes take no space ("" or "fish": none).
func Colorize(sh, color, text string) string {
	code := palette.Code(color)
	on, off := "\033[1;38;5;"+code+"m", "\033[0m"
	switch sh {
	case "bash":
		on, off = "\001"+on+"\002", "\001"+off+"\002"
	case "zsh":
		on, off = "%{"+on+"%}", "%{"+off+"%}"
	}
	return on + promptText(sh, text) + off
}

// promptHook returns the code that adds the segment to the user's existing prompt. It
// wraps the prompt as it is when the first prompt is drawn (fish: after config.fish, so
// prompts defined there are wrapped too), keeps the exit status the prompt sees, and
// runs kubewarp only while a cluster is selected.
func promptHook(sh string, o Options) string {
	if o.Prompt != PromptPlain && o.Prompt != PromptArrow {
		return ""
	}
	space := ""
	if o.Prompt == PromptPlain {
		space = " "
	}
	var b strings.Builder
	switch sh {
	case "fish":
		b.WriteString(`function __kubewarp_status
    return $argv[1]
end
function __kubewarp_segment
    test -n "$KUBEWARP_CLUSTER"; and command -q kubewarp; or return
`)
		if o.Prompt == PromptArrow {
			// Themes with prompt_segment (oh-my-fish agnoster and the like) join the
			// arrows themselves.
			b.WriteString(`    if functions -q prompt_segment
        set -l f (command kubewarp prompt --fields 2>/dev/null); or return
        set -l fg white
        contains -- $f[2] yellow cyan white orange; and set fg black
        prompt_segment $f[4] $fg "⎈ $f[1]"
        return
    end
`)
		}
		fmt.Fprintf(&b, `    command kubewarp prompt --style %s 2>/dev/null; and echo -n %s
end
function __kubewarp_prompt_install --on-event fish_prompt
    functions -e __kubewarp_prompt_install
    if functions -q fish_prompt
        functions -c fish_prompt __kubewarp_orig_prompt
    else
        function __kubewarp_orig_prompt
        end
    end
    function fish_prompt
        set -l s $status
        __kubewarp_segment
        __kubewarp_status $s
        __kubewarp_orig_prompt
    end
`, o.Prompt, fishQuote(space))
		if o.PromptRight {
			b.WriteString(`    if functions -q fish_right_prompt
        functions -c fish_right_prompt __kubewarp_orig_right_prompt
    else
        function __kubewarp_orig_right_prompt
        end
    end
    function fish_right_prompt
        set -l s $status
        set -l k
        test -n "$KUBEWARP_CLUSTER"; and command -q kubewarp; and set k (command kubewarp prompt --context 2>/dev/null | string collect)
        __kubewarp_status $s
        set -l o (__kubewarp_orig_right_prompt | string collect)
        echo -n -- $k
        test -n "$k" -a -n "$o"; and echo -n ' '
        echo -n -- $o
    end
`)
		}
		b.WriteString("end\n")
	case "zsh":
		fmt.Fprintf(&b, `__kubewarp_prompt() {
  local s=$? seg=
  [[ -n ${KUBEWARP_CLUSTER:-} ]] && seg="$(command kubewarp prompt --shell zsh --style %[1]s 2>/dev/null)"
  [[ -n $seg ]] && seg="$seg%[2]s"
  [[ $PROMPT == "${__kubewarp_last-}" ]] || __kubewarp_base=$PROMPT
  PROMPT="$seg$__kubewarp_base"
  __kubewarp_last=$PROMPT
`, o.Prompt, space)
		if o.PromptRight {
			b.WriteString(`  local r=
  [[ -n ${KUBEWARP_CLUSTER:-} ]] && r="$(command kubewarp prompt --shell zsh --context 2>/dev/null)"
  [[ $RPROMPT == "${__kubewarp_rlast-}" ]] || __kubewarp_rbase=$RPROMPT
  RPROMPT="$r${r:+${__kubewarp_rbase:+ }}$__kubewarp_rbase"
  __kubewarp_rlast=$RPROMPT
`)
		}
		b.WriteString(`  return $s
}
typeset -ga precmd_functions
(( ${precmd_functions[(Ie)__kubewarp_prompt]} )) || precmd_functions+=(__kubewarp_prompt)
`)
	case "bash":
		fmt.Fprintf(&b, `__kubewarp_prompt() {
  local s=$? seg=
  [ -n "${KUBEWARP_CLUSTER:-}" ] && seg="$(command kubewarp prompt --shell bash --style %[1]s 2>/dev/null)"
  [ -n "$seg" ] && seg="$seg%[2]s"
  [ "$PS1" = "${__kubewarp_last-}" ] || __kubewarp_base=$PS1
  PS1="$seg$__kubewarp_base"
  __kubewarp_last=$PS1
  return $s
}
case "${PROMPT_COMMAND:-}" in
  *__kubewarp_prompt*) ;;
  *) PROMPT_COMMAND="${PROMPT_COMMAND:+$PROMPT_COMMAND
}__kubewarp_prompt" ;;
esac
`, o.Prompt, space)
	}
	return b.String()
}

// promptText makes text safe inside a bash/zsh prompt string, which the shell expands
// (bash promptvars, zsh prompt_subst): $, ` and \ would run or change it and become "?";
// zsh's % is doubled. The text can come from a kubeconfig (the context name).
func promptText(sh, text string) string {
	switch sh {
	case "zsh":
		return strings.NewReplacer("$", "?", "`", "?", `\`, "?", "%", "%%").Replace(text)
	case "bash":
		return strings.NewReplacer("$", "?", "`", "?", `\`, "?").Replace(text)
	}
	return text
}

// Prompt styles.
const (
	PromptNone  = "none"
	PromptPlain = "plain"
	PromptArrow = "arrow"
)

// PromptStyles lists the styles `--prompt` accepts.
var PromptStyles = []string{PromptNone, PromptPlain, PromptArrow}

// ArrowGlyph is the Powerline separator (needs a Powerline or Nerd font).
const ArrowGlyph = "\ue0b0"

// light colours get black text on their background.
var light = map[string]bool{"yellow": true, "cyan": true, "white": true, "orange": true}

// Segment renders text for a prompt: plain = bold text in the colour (Colorize); arrow =
// a block in the colour followed by the Powerline arrow and a space.
func Segment(sh, style, color, text string) string {
	if style != PromptArrow {
		return Colorize(sh, color, text)
	}
	code, fg := palette.Code(color), "231"
	if light[color] {
		fg = "16"
	}
	wrap := func(esc string) string {
		switch sh {
		case "bash":
			return "\001" + esc + "\002"
		case "zsh":
			return "%{" + esc + "%}"
		}
		return esc
	}
	return wrap("\033[1;38;5;"+fg+";48;5;"+code+"m") + " " + promptText(sh, text) + " " +
		wrap("\033[0;38;5;"+code+"m") + ArrowGlyph + wrap("\033[0m") + " "
}

// TextColor returns the text colour for a block in color: black on light colours.
func TextColor(color string) string {
	if light[color] {
		return "black"
	}
	return "white"
}

func posixQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func fishQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return "'" + strings.ReplaceAll(s, "'", `\'`) + "'"
}
