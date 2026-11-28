package ui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	zone "github.com/lrstanley/bubblezone"
	"github.com/mattn/go-runewidth"

	"mtsh/internal/kube"
)

// Janelas sobre um pod (o menu de ações, a escolha do container e a
// confirmação de apagar) e a da pasta do cluster.

// askKubeDeletePod confirma antes de apagar o pod (com o foco em Cancelar).
func (m *Model) askKubeDeletePod(v *kubeView, p kube.Pod) {
	after := "Ele é um pod solto (sem deployment): some de vez, nada sobe no lugar."
	if p.Owner != "" {
		after = "Ele é gerenciado (" + p.Owner + "): um pod novo sobe no lugar. " +
			"É o jeito de reiniciar só este pod."
	}
	kctx := v.kctx.Name
	m.modal = &confirmModal{
		title: "Apagar pod", okLabel: "Apagar", focusOK: false,
		text: "Apagar o pod " + p.Name + " (ns " + p.Namespace + ") no cluster " + kctx + "?\n\n" + after,
		onOK: func(m *Model) tea.Cmd {
			return kubeAction(v, "apagando "+p.Name, func(ctx context.Context) (string, error) {
				return kube.DeletePod(ctx, kctx, p.Namespace, p.Name)
			})
		},
	}
}

// kubeContainerModal: pod com vários containers, escolhe em qual entrar (ou de qual ver os logs).
type kubeContainerModal struct {
	v        *kubeView
	p        kube.Pod
	logs     bool
	previous bool
	sel      int
}

func (cm *kubeContainerModal) open(m *Model, i int) tea.Cmd {
	m.modal = nil
	return m.startKubeSession(kubeSession{kctx: cm.v.kctx.Name, ns: cm.p.Namespace, pod: cm.p.Name,
		container: cm.p.Containers[i], logs: cm.logs, previous: cm.previous})
}

func (cm *kubeContainerModal) update(m *Model, msg tea.Msg) (tea.Cmd, bool) {
	if mm, ok := isLeftClick(msg); ok {
		if clicked("m:close", mm) {
			return nil, true
		}
		for i := range cm.p.Containers {
			if clicked(fmt.Sprintf("kc:%d", i), mm) {
				return cm.open(m, i), true
			}
		}
		return nil, false
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil, false
	}
	n := len(cm.p.Containers)
	switch key := k.String(); key {
	case "esc", "q":
		return nil, true
	case "up", "k", "shift+tab":
		cm.sel = (cm.sel + n - 1) % n
	case "down", "j", "tab":
		cm.sel = (cm.sel + 1) % n
	case "enter":
		return cm.open(m, cm.sel), true
	default:
		if len(key) == 1 && key >= "1" && key <= "9" && int(key[0]-'1') < n {
			return cm.open(m, int(key[0]-'1')), true
		}
	}
	return nil, false
}

func (cm *kubeContainerModal) view(m *Model) string {
	what := "Shell em qual container?"
	if cm.logs {
		what = "Logs de qual container?"
	}
	rows := []string{sDim.Render("  " + runewidth.Truncate(cm.p.Name, 50, "…")), ""}
	for i, c := range cm.p.Containers {
		line := fmt.Sprintf(" %d  %s", i+1, c)
		st := sFg
		if i == cm.sel {
			line = "›" + line[1:]
			st = sRowSelFocus
		}
		rows = append(rows, zone.Mark(fmt.Sprintf("kc:%d", i), st.Render(runewidth.FillRight(runewidth.Truncate(line, 50, "…"), 50))))
	}
	rows = append(rows, "", sFaint.Render("  enter ou o número escolhe · esc fecha"), "")
	return dialog(what, 58, strings.Join(rows, "\n"))
}

type kubePodMenu struct {
	v   *kubeView
	p   kube.Pod
	sel int
}

var kubePodActions = []struct{ key, label, desc string }{
	{"s", "Shell", "abre um terminal dentro do container"},
	{"l", "Logs", "acompanha os logs ao vivo"},
	{"p", "Logs anteriores", "do container que caiu (antes do último reinício)"},
	{"d", "Describe", "detalhes e eventos do pod"},
	{"v", "YAML", "o pod como YAML"},
	{"f", "Port-forward", "túnel de uma porta do pod pro seu computador"},
	{"y", "Copiar nome", "copia o nome do pod"},
	{"x", "Apagar", "apaga o pod (o deployment sobe outro)"},
}

func newKubePodMenu(v *kubeView, p kube.Pod) *kubePodMenu { return &kubePodMenu{v: v, p: p} }

func (pm *kubePodMenu) do(m *Model, key string) tea.Cmd {
	switch key {
	case "s":
		return m.kubeShell(pm.v, pm.p)
	case "l":
		return m.kubeLogs(pm.v, pm.p)
	case "p":
		return m.kubePrevLogs(pm.v, pm.p)
	case "f":
		m.modal = newKubeForwardModal(pm.v, pm.p.Namespace, "pod/"+pm.p.Name, pm.p.Name, pm.p.Ports)
	case "d":
		return kubeDescribe(pm.v, "pod", pm.p.Namespace, pm.p.Name, false)
	case "v":
		return kubeDescribe(pm.v, "pod", pm.p.Namespace, pm.p.Name, true)
	case "y":
		return copyCmd(pm.p.Name)
	case "x":
		m.askKubeDeletePod(pm.v, pm.p)
	}
	return nil
}

func (pm *kubePodMenu) update(m *Model, msg tea.Msg) (tea.Cmd, bool) {
	if mm, ok := isLeftClick(msg); ok {
		if clicked("m:close", mm) {
			return nil, true
		}
		for _, a := range kubePodActions {
			if clicked("kp:"+a.key, mm) {
				m.modal = nil
				return pm.do(m, a.key), true
			}
		}
		return nil, false
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil, false
	}
	switch key := k.String(); key {
	case "esc", "q":
		return nil, true
	case "up", "k", "shift+tab":
		pm.sel = (pm.sel + len(kubePodActions) - 1) % len(kubePodActions)
	case "down", "j", "tab":
		pm.sel = (pm.sel + 1) % len(kubePodActions)
	case "enter":
		m.modal = nil
		return pm.do(m, kubePodActions[pm.sel].key), true
	default:
		for _, a := range kubePodActions {
			if key == a.key {
				m.modal = nil
				return pm.do(m, key), true
			}
		}
	}
	return nil, false
}

func (pm *kubePodMenu) view(m *Model) string {
	p := pm.p
	rows := []string{
		sDim.Render("  ns "+p.Namespace+" · "+p.Ready+" · ") + kubeStatusStyle(p).Render(p.Status),
	}
	if len(p.Containers) > 1 {
		rows = append(rows, sFaint.Render("  containers: "+strings.Join(p.Containers, ", ")+" (shell e logs perguntam qual)"))
	}
	rows = append(rows, "")
	for i, a := range kubePodActions {
		line := fmt.Sprintf(" %s  %-12s %s", a.key, a.label, a.desc)
		st := sFg
		if i == pm.sel {
			line = "›" + line[1:]
			st = sRowSelFocus
		}
		rows = append(rows, zone.Mark("kp:"+a.key, st.Render(runewidth.FillRight(line, 56))))
	}
	rows = append(rows, "", sFaint.Render("  enter escolhe · esc fecha"), "")
	return dialog(runewidth.Truncate(p.Name, 54, "…"), 62, strings.Join(rows, "\n"))
}

// kubeFolderModal escolhe a pasta do cluster no menu. Os clusters vêm do
// kubeconfig; a pasta fica só na config do mtsh.
type kubeFolderModal struct {
	ctx     string
	folder  string
	folders []string // "" (raiz) + pastas de clusters
}

func newKubeFolderModal(m *Model, ctx string) *kubeFolderModal {
	return &kubeFolderModal{ctx: ctx, folder: m.cfg.KubeFolder(ctx), folders: append([]string{""}, m.cfg.KubeFolders...)}
}

func (km *kubeFolderModal) save(m *Model) {
	m.cfg.SetKubeFolder(km.ctx, km.folder)
	if m.persist() {
		for i, c := range m.kubeCtxs {
			if c.Name == km.ctx {
				m.showItem(rowCluster, i)
			}
		}
		m.say(km.ctx+" agora em "+folderLabel(km.folder), false)
	}
}

func (km *kubeFolderModal) update(m *Model, msg tea.Msg) (tea.Cmd, bool) {
	if mm, ok := isLeftClick(msg); ok {
		switch {
		case clicked("m:ok", mm):
			km.save(m)
			return nil, true
		case clicked("m:cancel", mm), clicked("m:close", mm):
			return nil, true
		case clicked("kf:folder", mm):
			km.folder = cycle(km.folders, km.folder, 1)
		}
		return nil, false
	}
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "esc":
			return nil, true
		case "enter":
			km.save(m)
			return nil, true
		case "left", "h", "up", "k":
			km.folder = cycle(km.folders, km.folder, -1)
		case "right", "l", "down", "j", " ":
			km.folder = cycle(km.folders, km.folder, 1)
		}
	}
	return nil, false
}

func (km *kubeFolderModal) view(m *Model) string {
	hint := "◂ ▸ escolhe · enter salva · esc fecha"
	if len(km.folders) == 1 {
		hint = "ainda não tem pasta de clusters: crie com + Pasta (ou n) na seção Clusters"
	}
	rows := []string{
		fieldRow("Pasta", true, zone.Mark("kf:folder", fieldBox(selectLabel(runewidth.Truncate(folderLabel(km.folder), 30, "…"), 34), 34))),
		"",
		sFaint.Render("  " + hint),
		"",
	}
	btns := button("m:cancel", " Cancelar ", false, false) + "  " + button("m:ok", " Salvar ", true, true)
	rows = append(rows, lipgloss.PlaceHorizontal(52, lipgloss.Right, btns), "")
	return dialog("Pasta de "+runewidth.Truncate(km.ctx, 30, "…"), 58, strings.Join(rows, "\n"))
}
