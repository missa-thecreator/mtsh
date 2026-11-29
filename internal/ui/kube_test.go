package ui

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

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

func typeKeys(m *Model, v *kubeView, s string) {
	for _, r := range s {
		m.kubeKey(v, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func TestBuscaNasListas(t *testing.T) {
	m := kubeTestModel(t)
	m.openKube(kube.Context{Name: "lab"})
	v := m.kubeVis[m.current()]
	v.on, v.focus = true, 1
	m.onKubeMsg(kubePodsMsg{v: v, ns: v.ns, pods: []kube.Pod{
		{Namespace: "app", Name: "web-1", Status: "Running"}, {Namespace: "app", Name: "api-1", Status: "CrashLoopBackOff"},
		{Namespace: "app", Name: "web-2", Status: "Running"}}})
	typeKeys(m, v, "/web")
	if !v.filtering || len(v.shownPods()) != 2 {
		t.Fatalf("busca 'web': %d pods", len(v.shownPods()))
	}
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyDown}) // seta navega sem sair da busca
	if v.sel != 1 || !v.filtering {
		t.Fatal("↓ devia andar na lista filtrada")
	}
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyEnter})
	if v.filtering || v.filter != "web" {
		t.Fatal("enter fixa a busca")
	}
	// o que s/L/d pegam é o pod da lista filtrada
	if p := v.shownPods()[v.sel]; p.Name != "web-2" {
		t.Fatalf("selecionado %s", p.Name)
	}
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyEsc})
	if v.filter != "" || len(v.shownPods()) != 3 || v.focus != 1 {
		t.Fatal("esc limpa a busca (e só isso)")
	}
	// busca pelo status também, e em tabelas por qualquer coluna
	typeKeys(m, v, "/crash")
	if len(v.shownPods()) != 1 {
		t.Fatal("busca pelo status")
	}
	v.filter, v.filtering = "", false
	v.view = kvServices
	m.onKubeTable(kubeTableMsg{v: v, view: kvServices, ns: v.ns, table: kube.Table{Columns: []string{"NOME", "TIPO"},
		Rows: []kube.Row{{Name: "web", Cells: []string{"web", "ClusterIP"}}, {Name: "lb", Cells: []string{"lb", "LoadBalancer"}}}}})
	typeKeys(m, v, "/loadbal")
	if r := v.rows(); len(r) != 1 || r[0].Name != "lb" {
		t.Fatalf("busca na tabela: %v", r)
	}
}

func TestApagarPodConfirma(t *testing.T) {
	m := kubeTestModel(t)
	m.openKube(kube.Context{Name: "lab"})
	v := m.kubeVis[m.current()]
	v.on, v.focus = true, 1
	m.onKubeMsg(kubePodsMsg{v: v, ns: v.ns, pods: []kube.Pod{{Namespace: "app", Name: "web-1", Owner: "ReplicaSet"}, {Namespace: "app", Name: "solto"}}})
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	c, ok := m.modal.(*confirmModal)
	if !ok || c.focusOK || !strings.Contains(c.text, "um pod novo sobe no lugar") {
		t.Fatalf("x devia confirmar com Cancelar em foco: %+v", m.modal)
	}
	// pelo menu do pod também, e o solto avisa que some de vez
	m.modal = nil
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyDown})
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyEnter})
	m.updateModal(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if c, ok := m.modal.(*confirmModal); !ok || !strings.Contains(c.text, "some de vez") {
		t.Fatalf("menu → x: %T", m.modal)
	}
}

func TestIntervaloSeAjusta(t *testing.T) {
	for _, c := range []struct {
		took time.Duration
		n    int
		want time.Duration
	}{
		{200 * time.Millisecond, 30, 3 * time.Second},    // cluster pequeno: 3s
		{2 * time.Second, 30, 10 * time.Second},          // kubectl lento: 5x o tempo
		{300 * time.Millisecond, 2000, 10 * time.Second}, // lista enorme: no mínimo 10s
		{20 * time.Second, 10, 30 * time.Second},         // nunca passa de 30s
	} {
		if got := kubeInterval(c.took, c.n); got != c.want {
			t.Errorf("kubeInterval(%v, %d) = %v, quero %v", c.took, c.n, got, c.want)
		}
	}
}

func TestLogsAnterioresEDeployment(t *testing.T) {
	m := kubeTestModel(t)
	m.openKube(kube.Context{Name: "lab"})
	v := m.kubeVis[m.current()]
	m.kubePrevLogs(v, kube.Pod{Namespace: "app", Name: "web-1"})
	if !v.msgErr {
		t.Fatal("pod que nunca reiniciou não tem logs anteriores")
	}
	m.kubePrevLogs(v, kube.Pod{Namespace: "app", Name: "web-1", Restarts: 3})
	if k := m.kubeSess[m.current()]; k == nil || !k.previous || k.tabName() != "logs anteriores web-1" {
		t.Fatalf("aba: %+v", k)
	}
	m.tab = m.indexOf(m.clusterSession("lab"))
	v.on, v.focus, v.view = true, 1, kvDeployments
	m.onKubeTable(kubeTableMsg{v: v, view: kvDeployments, ns: v.ns, table: kube.Table{Columns: []string{"NOME"},
		Rows: []kube.Row{{Kind: "deployment", Namespace: "app", Name: "web", Selector: "app=web", Cells: []string{"web"}}}}})
	m.kubeKey(v, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("L")})
	if k := m.kubeSess[m.current()]; k == nil || k.selector != "app=web" || k.tabName() != "logs deployment web" {
		t.Fatalf("logs do deployment: %+v", k)
	}
}

func TestBuscaNosLogs(t *testing.T) {
	m := kubeTestModel(t)
	m.openKube(kube.Context{Name: "lab"})
	m.startKubeSession(kubeSession{kctx: "lab", ns: "app", pod: "web-1", logs: true})
	s, k := m.current(), m.kubeSess[m.current()]
	m.sessionKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("/err")})
	if !k.finding || k.find != "err" {
		t.Fatalf("/ devia abrir a busca: %+v", k)
	}
	if bar := ansi.Strip(kubeLogsBar(k, 80)); !strings.Contains(bar, "/ err") {
		t.Fatalf("barra: %q", bar)
	}
	m.sessionKey(tea.KeyMsg{Type: tea.KeyEnter})
	if k.finding || !k.findMiss { // o "kubectl" do teste não escreve nada: não acha
		t.Fatal("enter busca (e aqui não acha)")
	}
	m.sessionKey(tea.KeyMsg{Type: tea.KeyEsc})
	if k.find != "" || m.current() != s || m.modal != nil {
		t.Fatal("esc com busca só sai da busca, não fecha a aba")
	}
}

func fakeKubectl(t *testing.T, script string) {
	t.Helper()
	p := t.TempDir() + "/kubectl"
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	old := kube.Bin
	kube.Bin = p
	t.Cleanup(func() { kube.Bin = old })
}

func TestTunelDoBancoViaCluster(t *testing.T) {
	fakeKubectl(t, "echo \"Forwarding from 127.0.0.1:$9\"; sleep 60\n")
	addr, closeFn, err := kubeTunnel("lab", "banco", "postgres", 5432, func() bool { return false })
	if err != nil || !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("túnel: %q %v", addr, err)
	}
	closeFn()
	var out []byte
	for i := 0; i < 30; i++ {
		time.Sleep(100 * time.Millisecond)
		out, _ = exec.Command("sh", "-c", "ps -eo pid,pgid,stat,args | grep '[s]leep 60'").Output()
		if len(out) == 0 {
			break
		}
	}
	if len(out) != 0 {
		t.Fatalf("fechar devia matar o kubectl (o grupo todo):\n%s", out)
	}
	// erro do kubectl volta como erro, com a mensagem dele
	fakeKubectl(t, "echo 'error: services \"postgres\" not found' >&2; exit 1\n")
	if _, _, err := kubeTunnel("lab", "banco", "postgres", 5432, func() bool { return false }); err == nil ||
		!strings.Contains(err.Error(), `services "postgres" not found`) {
		t.Fatalf("erro: %v", err)
	}
}

func TestBancoViaClusterNoFormulario(t *testing.T) {
	m := kubeTestModel(t)
	m.kubeCtxs = []kube.Context{{Name: "lab"}}
	f := newDBForm(m, -1, "")
	if !slices.Contains(f.vias, "kube:lab") {
		t.Fatalf("o cluster devia aparecer no Acesso: %v", f.vias)
	}
	f.name.SetValue("pg-cluster")
	f.via = "kube:lab"
	f.host.SetValue("postgres") // sem namespace
	if f.save(m) || !strings.Contains(f.err, "namespace/service") {
		t.Fatalf("devia pedir namespace/service: %q", f.err)
	}
	f.host.SetValue("banco/postgres")
	if !f.save(m) {
		t.Fatalf("salvar: %q", f.err)
	}
	d := m.cfg.Databases[0]
	if kctx, ok := d.KubeContext(); !ok || kctx != "lab" {
		t.Fatalf("via: %+v", d)
	}
	if ns, svc := d.KubeService(); ns != "banco" || svc != "postgres" {
		t.Fatalf("service: %s/%s", ns, svc)
	}
	if viaShort(d.Via) != "cluster lab" {
		t.Fatalf("rótulo: %q", viaShort(d.Via))
	}
}
