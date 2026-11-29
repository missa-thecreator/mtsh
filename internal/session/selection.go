package session

import (
	"strings"
	"unicode"

	"mtsh/internal/vt10x"
)

// Seleção de texto com o mouse e colagem.
//
// O mtsh liga o modo de mouse do terminal (pra abas, cards e rodinha), então o
// terminal de fora não consegue mais selecionar texto. A seleção é feita aqui,
// como no tmux: arrastar marca o trecho, e SelectionText devolve o texto.
//
// As linhas são guardadas num número "estável": a linha 0 é a primeira que já
// passou pelo terminal, contando as que saíram do histórico pelo limite. Assim
// o trecho marcado não escorrega quando chega saída nova.

// Point é uma célula: coluna X na linha estável Line.
type Point struct{ X, Line int }

func (p Point) before(q Point) bool {
	return p.Line < q.Line || (p.Line == q.Line && p.X < q.X)
}

// base é o número estável da linha 0 do histórico atual (precisa do lock do term).
func (s *Session) base() int { return s.term.HistoryPushed() - s.term.HistoryLen() }

// PointAt converte uma célula da aba (x, y a partir do canto de cima) em Point,
// levando em conta quanto a pessoa rolou.
func (s *Session) PointAt(x, y int) Point {
	s.mu.Lock()
	off := s.offset
	s.mu.Unlock()
	s.term.Lock()
	defer s.term.Unlock()
	cols, rows := s.term.Size()
	hl := s.term.HistoryLen()
	off = min(off, hl)
	x, y = max(0, min(x, cols-1)), max(0, min(y, rows-1))
	return Point{X: x, Line: s.base() + hl - off + y}
}

// StartSelection começa uma seleção em p (ainda vazia).
func (s *Session) StartSelection(p Point) {
	s.mu.Lock()
	s.selOn, s.selA, s.selB = true, p, p
	s.mu.Unlock()
}

// ExtendSelection move a ponta solta da seleção até p.
func (s *Session) ExtendSelection(p Point) {
	s.mu.Lock()
	if s.selOn {
		s.selB = p
	}
	s.mu.Unlock()
}

// ClearSelection apaga a seleção.
func (s *Session) ClearSelection() {
	s.mu.Lock()
	s.selOn = false
	s.mu.Unlock()
}

// HasSelection diz se tem algum trecho marcado (mais que um clique parado).
func (s *Session) HasSelection() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selOn && s.selA != s.selB
}

// selRange devolve o começo e o fim da seleção, em ordem (precisa de s.mu).
func (s *Session) selRange() (from, to Point, ok bool) {
	if !s.selOn || s.selA == s.selB {
		return Point{}, Point{}, false
	}
	from, to = s.selA, s.selB
	if to.before(from) {
		from, to = to, from
	}
	return from, to, true
}

// selected diz se a célula (x, linha estável) está dentro de [from, to].
func selected(x, line int, from, to Point) bool {
	if line < from.Line || line > to.Line {
		return false
	}
	if line == from.Line && x < from.X {
		return false
	}
	if line == to.Line && x > to.X {
		return false
	}
	return true
}

// row devolve as células da linha estável line, ou nil se ela já não existe
// mais (precisa do lock do term).
func (s *Session) row(line int) []vt10x.Glyph {
	cols, rows := s.term.Size()
	idx := line - s.base()
	hl := s.term.HistoryLen()
	switch {
	case idx < 0 || idx >= hl+rows:
		return nil
	case idx < hl:
		return s.term.HistoryLine(idx)
	}
	out := make([]vt10x.Glyph, cols)
	for x := range out {
		out[x] = s.term.Cell(x, idx-hl)
	}
	return out
}

// SelectionText devolve o texto marcado. Linhas que o terminal quebrou por
// falta de espaço voltam a ser uma só; espaços no fim de cada linha somem.
func (s *Session) SelectionText() string {
	s.mu.Lock()
	from, to, ok := s.selRange()
	s.mu.Unlock()
	if !ok {
		return ""
	}
	s.term.Lock()
	defer s.term.Unlock()

	var b strings.Builder
	for line := from.Line; line <= to.Line; line++ {
		cells := s.row(line)
		x0, x1 := 0, len(cells)-1
		if line == from.Line {
			x0 = from.X
		}
		if line == to.Line {
			x1 = min(x1, to.X)
		}
		var l strings.Builder
		wrapped := false
		for x := x0; x <= x1 && x < len(cells); x++ {
			ch := cells[x].Char
			if ch == 0 || ch < ' ' {
				ch = ' '
			}
			l.WriteRune(ch)
			wrapped = cells[x].Mode&attrWrap != 0
		}
		text := l.String()
		if !wrapped || x1 < len(cells)-1 {
			text = strings.TrimRight(text, " ")
			wrapped = false
		}
		b.WriteString(text)
		if line < to.Line && !wrapped {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// Paste manda um texto colado pro servidor. Quebras de linha viram enter
// (\r), como num terminal. Se o programa remoto pediu "bracketed paste" (bash,
// zsh, vim…), o texto vai entre \e[200~ e \e[201~: assim um trecho com várias
// linhas não sai executando comando por comando.
func (s *Session) Paste(text string) {
	if text == "" {
		return
	}
	text = strings.ReplaceAll(text, "\r\n", "\r")
	text = strings.ReplaceAll(text, "\n", "\r")
	if s.mode()&vt10x.ModeBracketedPaste != 0 {
		// um fim de colagem no meio do texto encerraria a colagem antes da hora
		text = strings.ReplaceAll(text, "\x1b[201~", "")
		text = "\x1b[200~" + text + "\x1b[201~"
	}
	s.ScrollToBottom()
	s.Write([]byte(text))
}

// ---- busca no histórico ----

// lineText é o texto de uma linha estável, uma runa por célula (assim a posição
// na string é a coluna na tela), já em minúsculas pra comparar.
func lineText(cells []vt10x.Glyph) []rune {
	out := make([]rune, len(cells))
	for i, c := range cells {
		ch := c.Char
		if ch == 0 || ch < ' ' {
			ch = ' '
		}
		out[i] = unicode.ToLower(ch)
	}
	return out
}

// indexRunes acha q em t a partir de from (ou o último antes de from, se back).
func indexRunes(t, q []rune, from int, back bool) int {
	match := func(i int) bool {
		for j := range q {
			if t[i+j] != q[j] {
				return false
			}
		}
		return true
	}
	if back {
		for i := min(from, len(t)-len(q)); i >= 0; i-- {
			if match(i) {
				return i
			}
		}
		return -1
	}
	for i := max(0, from); i <= len(t)-len(q); i++ {
		if match(i) {
			return i
		}
	}
	return -1
}

// Find procura q (sem diferenciar maiúsculas) no histórico e na tela. Sem
// again, começa do fim (o mais recente) subindo; com again, continua da última
// achada: up=true pega a anterior (mais antiga), up=false a seguinte. Marca o
// trecho como seleção e rola até ele. Devolve se achou.
func (s *Session) Find(q string, up, again bool) bool {
	qr := []rune(strings.ToLower(q))
	if len(qr) == 0 {
		return false
	}
	s.term.Lock()
	cols, rows := s.term.Size()
	hl := s.term.HistoryLen()
	base := s.base()
	first, last := base, base+hl+rows-1
	s.mu.Lock()
	line, x := last, cols // começa depois do fim, subindo
	if !up {
		line, x = first, -1
	}
	if again && s.findOn {
		line, x = s.findAt.Line, s.findAt.X
	}
	s.mu.Unlock()
	step := 1
	if up {
		step = -1
	}
	for l := line; l >= first && l <= last; l += step {
		t := lineText(s.row(l))
		var col int
		switch {
		case l != line && up:
			col = indexRunes(t, qr, len(t), true)
		case l != line:
			col = indexRunes(t, qr, 0, false)
		case up:
			col = indexRunes(t, qr, x-1, true)
		default:
			col = indexRunes(t, qr, x+1, false)
		}
		if col < 0 {
			continue
		}
		s.term.Unlock()
		s.mu.Lock()
		s.findOn, s.findAt = true, Point{X: col, Line: l}
		s.selOn, s.selA, s.selB = true, Point{X: col, Line: l}, Point{X: col + len(qr) - 1, Line: l}
		// rola pra linha achada ficar no meio da tela (ou na tela atual, se já estiver nela)
		if idx := l - base; idx < hl {
			s.offset = max(0, min(hl, hl-idx+rows/2))
		} else {
			s.offset = 0
		}
		s.mu.Unlock()
		return true
	}
	s.term.Unlock()
	return false
}

// EndFind esquece a busca (e o trecho marcado por ela).
func (s *Session) EndFind() {
	s.mu.Lock()
	if s.findOn {
		s.selOn = false
	}
	s.findOn = false
	s.mu.Unlock()
}
