package ui

import (
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"mtsh/internal/kube"
	"mtsh/internal/session"
)

// kubeTestModel é um Model sem kubectl de verdade (ele leria o kubeconfig de
// quem roda o teste) e com um shell que não faz nada.
func kubeTestModel(t *testing.T) *Model {
	old, oldShell := kube.Bin, os.Getenv("SHELL")
	kube.Bin = "true"
	os.Setenv("SHELL", "true")
	t.Cleanup(func() { kube.Bin = old; os.Setenv("SHELL", oldShell) })
	m := dbTestModel(t)
	m.kubeSess = map[*session.Session]*kubeSession{}
	m.kubeVis = map[*session.Session]*kubeView{}
	return m
}

func TestClusterAbreNoTerminalEAltV(t *testing.T) {
	m := kubeTestModel(t)
	m.openKube(kube.Context{Name: "lab"})
	s := m.current()
	if s == nil || m.kubeSess[s] == nil || !m.kubeSess[s].term {
		t.Fatal("o cluster devia abrir numa aba de terminal")
	}
	k := m.kubeSess[s]
	data, err := os.ReadFile(k.kubeconfig)
	if err != nil || !strings.Contains(string(data), `current-context: "lab"`) {
		t.Fatalf("kubeconfig provisório: %q %v", data, err)
	}
	if m.currentKube() != nil {
		t.Fatal("começa no terminal, não na visualização")
	}
	m.sessionKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("v"), Alt: true})
	if v := m.currentKube(); v == nil || v.kctx.Name != "lab" {
		t.Fatal("alt+v devia mostrar a visualização")
	}
	m.sessionKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("v"), Alt: true})
	if m.currentKube() != nil {
		t.Fatal("alt+v de novo devia voltar pro terminal")
	}
	// abrir o mesmo cluster de novo só volta pra aba
	m.tab = 0
	m.openKube(kube.Context{Name: "lab"})
	if len(m.sessions) != 1 || m.current() != s {
		t.Fatal("abriu outra aba pro mesmo cluster")
	}
	m.closeTab(1)
	if _, err := os.Stat(k.kubeconfig); !os.IsNotExist(err) {
		t.Fatal("o kubeconfig provisório devia ser apagado ao fechar a aba")
	}
}

// fechar a aba de logs/shell de um pod volta pra visualização do cluster, não pro Início
func TestFecharAbaDePodVoltaProCluster(t *testing.T) {
	m := kubeTestModel(t)
	m.openKube(kube.Context{Name: "lab"})
	cluster := m.current()
	m.startKubeSession(kubeSession{kctx: "lab", ns: "app", pod: "web-1", logs: true})
	if m.current() == cluster {
		t.Fatal("os logs deviam abrir em outra aba")
	}
	m.closeTab(m.tab)
	if m.current() != cluster || m.currentKube() == nil {
		t.Fatalf("depois de fechar os logs foi pra aba %d, quero a visualização do cluster", m.tab)
	}
	// sem a aba do cluster: aí sim volta pro Início
	m.closeTab(m.indexOf(cluster))
	m.startKubeSession(kubeSession{kctx: "lab", ns: "app", pod: "web-1"})
	m.closeTab(m.tab)
	if m.tab != 0 {
		t.Fatalf("sem a aba do cluster devia ir pro Início, foi pra %d", m.tab)
	}
}

// a coluna de status (que diz o que está errado) é a última a encolher
func TestTableWidthsProtegeStatus(t *testing.T) {
	cols := []string{"NOME", "HOST", "DESTINO"}
	rows := []kube.Row{{Cells: []string{"site-storage", "storage.example.com", "minio:9000 (não existe)"}}}
	ws := tableWidths(cols, rows, 50, 2)
	if ws[2] != len([]rune("minio:9000 (não existe)")) {
		t.Fatalf("status encolheu: %v", ws)
	}
	if total := ws[0] + ws[1] + ws[2] + 7; total > 50 {
		t.Fatalf("não coube: %v (%d)", ws, total)
	}
}

// e no YAML pede confirmação e só então abre o kubectl edit numa aba
func TestYAMLEditaComConfirmacao(t *testing.T) {
	m := kubeTestModel(t)
	m.openKube(kube.Context{Name: "lab"})
	v := m.kubeVis[m.current()]
	m.onKubeMsg(kubeDescribeMsg{v: v, title: "x.yaml", text: "a: 1", kind: "deployment", ns: "app", name: "web", yaml: true})
	vm, ok := m.modal.(*valueModal)
	if !ok || vm.onEdit == nil {
		t.Fatal("o YAML devia abrir com a opção de editar")
	}
	m.updateModal(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("e")})
	c, ok := m.modal.(*confirmModal)
	if !ok || !strings.Contains(c.text, "deployment/web") {
		t.Fatalf("devia pedir confirmação, modal = %T", m.modal)
	}
	before := len(m.sessions)
	c.onOK(m)
	if len(m.sessions) != before+1 || m.kubeSess[m.current()].edit != "deployment/web" {
		t.Fatal("confirmar devia abrir a aba do kubectl edit")
	}
	// o describe não tem edição
	m.onKubeMsg(kubeDescribeMsg{v: v, title: "describe", text: "x", kind: "pod", name: "p"})
	if m.modal.(*valueModal).onEdit != nil {
		t.Fatal("describe não devia oferecer edição")
	}
}

func TestRBACEscondeSistema(t *testing.T) {
	m := kubeTestModel(t)
	m.openKube(kube.Context{Name: "lab"})
	v := m.kubeVis[m.current()]
	v.on, v.focus, v.view = true, 1, kvRBAC
	m.onKubeTable(kubeTableMsg{v: v, view: kvRBAC, ns: v.ns, table: kube.Table{Columns: []string{"BINDING", "NAMESPACE", "NOME", "SUJEITO", "PAPEL"}, StatusCol: 4,
		Rows: []kube.Row{{Name: "meu", Cells: []string{"cluster", "", "meu", "user ana", "x"}},
			{Name: "system:a", System: true, Cells: []string{"cluster", "", "system:a", "group x", "y"}}}}})
	if len(v.rows()) != 1 || !strings.Contains(ansi.Strip(m.kubeBar(v, 1, true)), "+1 do sistema") {
		t.Fatal("as do sistema deviam ficar escondidas, com aviso")
	}
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	if len(v.rows()) != 2 {
		t.Fatal("a devia mostrar as do sistema")
	}
}

func TestDeploymentEscalarEReiniciarConfirmam(t *testing.T) {
	m := kubeTestModel(t)
	m.openKube(kube.Context{Name: "lab"})
	v := m.kubeVis[m.current()]
	v.on, v.focus, v.view = true, 1, kvDeployments
	m.onKubeTable(kubeTableMsg{v: v, view: kvDeployments, ns: v.ns, table: kube.Table{
		Columns: []string{"NAMESPACE", "NOME", "PRONTOS", "STATUS"}, StatusCol: 3,
		Rows: []kube.Row{{Kind: "deployment", Namespace: "app", Name: "web", Cells: []string{"app", "web", "2/3", "subindo"}}}}})
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("S")})
	sm, ok := m.modal.(*kubeScaleModal)
	if !ok || sm.cur != 3 || sm.in.Value() != "3" {
		t.Fatalf("escalar devia abrir com as réplicas de hoje (3): %T", m.modal)
	}
	sm.in.SetValue("abc")
	if _, done := sm.submit(m); done || sm.err == "" {
		t.Fatal("número inválido devia dar erro")
	}
	sm.in.SetValue("3")
	if cmd, done := sm.submit(m); !done || cmd != nil {
		t.Fatal("mesmo número não devia mexer no cluster")
	}
	m.modal = nil
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("R")})
	c, ok := m.modal.(*confirmModal)
	if !ok || c.focusOK || !strings.Contains(c.text, "Reiniciar web") {
		t.Fatal("reiniciar devia confirmar, com Cancelar em foco")
	}
}

func TestPodComVariosContainersPergunta(t *testing.T) {
	m := kubeTestModel(t)
	m.openKube(kube.Context{Name: "lab"})
	v := m.kubeVis[m.current()]
	p := kube.Pod{Namespace: "app", Name: "web-1", Containers: []string{"web", "proxy"}}
	m.kubeLogs(v, p)
	cm, ok := m.modal.(*kubeContainerModal)
	if !ok || !cm.logs {
		t.Fatal("devia perguntar o container")
	}
	m.updateModal(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2")})
	k := m.kubeSess[m.current()]
	if k == nil || k.container != "proxy" || !k.logs || k.tabName() != "logs web-1/proxy" {
		t.Fatalf("aba: %+v", k)
	}
}

// tab vai e volta dos namespaces; do lado direito, ← → trocam de lista
func TestSetasTrocamDeLista(t *testing.T) {
	m := kubeTestModel(t)
	m.openKube(kube.Context{Name: "lab"})
	v := m.kubeVis[m.current()]
	v.on, v.focus = true, 1
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyRight})
	if v.view != kvDeployments || v.focus != 1 {
		t.Fatalf("→ devia ir pra Deployments: view %d foco %d", v.view, v.focus)
	}
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyLeft})
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyLeft})
	if v.view != kvRBAC {
		t.Fatalf("← antes da primeira devia dar a volta pra última: %d", v.view)
	}
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyTab})
	if v.focus != 0 {
		t.Fatal("tab devia ir pros namespaces")
	}
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyRight})
	if v.focus != 0 || v.view != kvRBAC {
		t.Fatal("nos namespaces, → não faz nada")
	}
}
