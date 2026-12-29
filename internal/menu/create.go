// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nfp007/kubewarp/internal/config"
)

// createNew is the option value of "create new…" in the first create dialog (no cluster
// name can be empty).
const createNew = ""

// startCreate opens the create dialogs. Kubeconfig files in the kube dir that the list
// does not have yet are offered first; a name that is one of them adds that file.
func (m Model) startCreate(name string) Model {
	unlisted := m.mgr.Unlisted()
	if u, ok := findUnlisted(unlisted, name); ok && u.Problem == "" {
		return m.askAdd(u)
	}
	if name != "" || len(unlisted) == 0 {
		return m.askNew(name, unlisted)
	}
	w := 0
	for _, u := range unlisted {
		w = max(w, utf8.RuneCountInString(u.Name))
	}
	var opts []option
	for _, u := range unlisted {
		detail, style := u.Server, ColorStyle(u.Color)
		if u.Problem != "" {
			detail, style = u.Problem, dim
		}
		opts = append(opts, option{
			value: u.Name, style: style,
			label: fmt.Sprintf("%-*s  %-10s  %s", w, u.Name, typeLabel(u.Type), detail),
		})
	}
	opts = append(opts, option{value: createNew, label: "create new…", style: plain})
	return m.open(dialog{
		title: "New cluster: add or create", options: opts,
		hint: fmt.Sprintf("%d kubeconfig file(s) not in the list", len(unlisted)),
		apply: func(m Model, v string) (Model, error) {
			if v == createNew {
				return m.askNew("", unlisted), nil
			}
			u, _ := findUnlisted(unlisted, v)
			if u.Problem != "" {
				return m, fmt.Errorf("%s: %s", u.Name, u.Problem)
			}
			return m.askAdd(u), nil
		},
	})
}

func findUnlisted(list []Unlisted, name string) (Unlisted, bool) {
	i := slices.IndexFunc(list, func(u Unlisted) bool { return u.Name == name })
	if i < 0 || name == "" {
		return Unlisted{}, false
	}
	return list[i], true
}

// askAdd adds an existing kubeconfig file to the list; only the colour is asked.
func (m Model) askAdd(u Unlisted) Model {
	opts := colorOptions()
	hint := "the file stays as it is"
	if u.Server != "" {
		hint = u.Server + " · " + hint
	}
	return m.open(dialog{
		title: "Add " + u.Name + " (" + typeLabel(u.Type) + "): colour", options: opts,
		cursor: preselect(opts, u.Color), hint: hint,
		apply: func(m Model, c string) (Model, error) {
			if err := m.mgr.Add(u.Name, u.Type, c); err != nil {
				return m, err
			}
			msg := fmt.Sprintf("added %s (%s)", u.Name, typeLabel(u.Type))
			if m.exitAfter {
				return m.finish(Result{Kind: Cancelled, Message: msg}), nil
			}
			return m.reload(u.Name).recheck(u.Name).say("%s", msg), nil
		},
	})
}

// askNew runs the dialogs for a new kubeconfig: name, type, colour, then the API URL
// (OpenShift) or the kubeconfig to copy (Kubernetes), then the login or the editor. A
// name of an unlisted file switches to adding that file.
func (m Model) askNew(name string, unlisted []Unlisted) Model {
	nc := NewCluster{}
	askName := dialog{
		title: "New cluster: name", input: true, value: name, hint: "letters, digits, . _ -",
		apply: func(m Model, v string) (Model, error) {
			v = strings.TrimSpace(v)
			if u, ok := findUnlisted(unlisted, v); ok {
				if u.Problem != "" {
					return m, fmt.Errorf("%s exists but cannot be added: %s", u.Name, u.Problem)
				}
				return m.askAdd(u), nil
			}
			if err := m.mgr.CheckName(v); err != nil {
				return m, err
			}
			nc.Name = v
			opts := typeOptions()
			return m.open(dialog{
				title: "New cluster " + v + ": type", options: opts, cursor: preselect(opts, config.TypeKubernetes),
				apply: func(m Model, t string) (Model, error) {
					nc.Type = t
					opts := colorOptions()
					return m.open(dialog{
						title: "New cluster " + v + ": colour", options: opts, cursor: preselect(opts, config.DefaultColor),
						apply: func(m Model, c string) (Model, error) {
							nc.Color = c
							if nc.Type == config.TypeOpenShift {
								return m.open(dialog{
									title: "New cluster " + v + ": API URL", input: true, value: "https://api.",
									hint: "then the browser login (oc login -w) writes the kubeconfig",
									apply: func(m Model, u string) (Model, error) {
										u = strings.TrimSpace(u)
										if err := checkAPIURL(u); err != nil {
											return m, err
										}
										nc.URL = u
										return m.create(nc), nil
									},
								}), nil
							}
							return m.open(dialog{
								title: "New cluster " + v + ": kubeconfig to copy", input: true,
								hint: "path of an existing kubeconfig; empty = a template in your editor",
								apply: func(m Model, p string) (Model, error) {
									nc.CopyFrom = strings.TrimSpace(p)
									return m.create(nc), nil
								},
							}), nil
						},
					}), nil
				},
			}), nil
		},
	}
	if u, ok := findUnlisted(unlisted, name); ok {
		askName.err = fmt.Sprintf("%s exists but cannot be added: %s", u.Name, u.Problem)
	} else if name != "" {
		if err := m.mgr.CheckName(name); err != nil {
			askName.err = err.Error()
		}
	}
	return m.open(askName)
}

func (m Model) create(nc NewCluster) Model {
	ctx := m.ctx()
	return m.inTerminal(true, func(in io.Reader, out io.Writer) error {
		return m.mgr.Create(ctx, nc, in, out)
	}, func(m Model, err error) Model {
		if err != nil {
			m = m.reload(m.cursorName()).fail(fmt.Errorf("%s not created: %w", nc.Name, err))
		} else {
			m = m.reload(nc.Name).recheck(nc.Name).say("created %s (%s)", nc.Name, typeLabel(nc.Type))
		}
		if m.exitAfter {
			return m.finish(Result{Kind: Cancelled})
		}
		return m
	})
}

// checkServerURL accepts an https URL with a host and a valid port, if any: over http the
// login would be readable on the way.
func checkServerURL(u string) error {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "https" || p.Hostname() == "" {
		return errors.New("enter a URL like https://api.example.com:6443")
	}
	return nil
}

// checkAPIURL accepts an https URL with a complete host name (not the "https://api."
// the dialog starts with).
func checkAPIURL(u string) error {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "https" || p.Hostname() == "" || strings.HasSuffix(p.Hostname(), ".") {
		return errors.New("enter the full API URL, e.g. https://api.example.com:6443")
	}
	return nil
}
