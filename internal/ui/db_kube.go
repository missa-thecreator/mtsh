package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"mtsh/internal/dbconn"
	"mtsh/internal/kube"
)

// Banco num cluster Kubernetes: o mtsh chega nele por um kubectl
// port-forward até o service, em segundo plano.

// dbConnectKube chega no banco por um port-forward do kubectl até o service
// (namespace/service no Host). O kubectl roda em segundo plano, sem aba, e
// some quando a aba do banco fecha.
func (m *Model) dbConnectKube(v *dbView, kctx, pass string) tea.Cmd {
	cfg := v.cfg
	ns, svc := cfg.KubeService()
	port := cfg.Port
	if port == 0 {
		port = dbconn.DefaultPort(cfg.Engine)
	}
	if svc == "" {
		v.say("falta o service: edite o banco e preencha o Host como namespace/service", true)
		return nil
	}
	v.connecting = true
	v.say("abrindo o port-forward até "+ns+"/"+svc+"…", false)
	return func() tea.Msg {
		addr, closeT, err := kubeTunnel(kctx, ns, svc, port, func() bool { return v.closed })
		if err != nil {
			return dbConnectedMsg{v: v, err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		db, err := dbconn.Open(ctx, cfg.Engine, addr, cfg.User, pass, cfg.DB)
		if err != nil {
			closeT()
			return dbConnectedMsg{v: v, err: err}
		}
		c := &dbConn{db: db, close: closeT, addr: addr, pass: pass}
		c.listDBs = cfg.Engine == dbconn.Postgres && cfg.DB == ""
		c.current, c.items, err = dbconn.Objects(ctx, db, cfg.Engine, c.listDBs)
		return dbConnectedMsg{v: v, conn: c, err: err}
	}
}

// kubeTunnel abre o port-forward em segundo plano numa porta local livre e
// espera ela aceitar conexão. close mata o kubectl (e o laço que o reabre).
func kubeTunnel(kctx, ns, svc string, port int, stop func() bool) (addr string, closeFn func(), err error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	local := l.Addr().(*net.TCPAddr).Port
	l.Close()
	c := kube.PortForwardCmd(kctx, ns, "svc/"+svc, local, port)
	out := &lockedBuffer{}
	c.Stdout, c.Stderr = out, out
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // o grupo todo morre junto (sh + kubectl)
	if err := c.Start(); err != nil {
		return "", nil, err
	}
	exited := make(chan struct{})
	go func() { c.Wait(); close(exited) }()
	closeFn = func() { syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
	addr = fmt.Sprintf("127.0.0.1:%d", local)
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			msg := strings.TrimSpace(out.String())
			if i := strings.LastIndex(msg, "error:"); i >= 0 {
				msg = msg[i:]
			}
			if msg == "" {
				msg = "o kubectl port-forward saiu sem dizer o motivo"
			}
			return "", nil, fmt.Errorf("não abriu o port-forward: %s", firstLineOf(msg))
		default:
		}
		if stop() {
			closeFn()
			return "", nil, errors.New("cancelado")
		}
		// o kubectl avisa quando a porta local está aberta (conectar pra testar
		// chegaria até o banco e deixaria lixo no log dele)
		if strings.Contains(out.String(), "Forwarding from") {
			return addr, closeFn, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	closeFn()
	return "", nil, errors.New("o port-forward não abriu em 30s")
}

// lockedBuffer é um bytes.Buffer que aguenta escrita (do kubectl) e leitura ao mesmo tempo.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func firstLineOf(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}
