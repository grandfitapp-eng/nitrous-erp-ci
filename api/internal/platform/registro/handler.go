package registro

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"nitrous/api/internal/platform/apperr"
	"nitrous/api/internal/platform/authctx"
	"nitrous/api/internal/platform/observ"
)

const (
	omitida  = "[chave não prevista]"
	ilegivel = "[valor ilegível]"
)

// camada é um WithAttrs ou um WithGroup, aplicados na hora de escrever para os campos do contexto ficarem sempre no topo.
type camada struct {
	grupo string
	attrs []slog.Attr
}

type handler struct {
	base    slog.Handler
	versao  string
	camadas []camada
}

// Novo envolve o handler do processo: completa cada registro com os campos do contexto, mascara todo texto com a lista
// única de dados pessoais (observ.Mascarar) e omite o valor de chave que não está na lista. Registrar nunca falha a
// operação: o que não dá para ler sai como «[valor ilegível]».
func Novo(base slog.Handler) slog.Handler { return &handler{base: base, versao: observ.Release()} }

func (h *handler) Enabled(ctx context.Context, n slog.Level) bool { return h.base.Enabled(ctx, n) }

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return h.mais(camada{attrs: limpar(attrs)})
}

func (h *handler) WithGroup(nome string) slog.Handler {
	if nome == "" {
		return h
	}
	return h.mais(camada{grupo: nome})
}

func (h *handler) mais(c camada) slog.Handler {
	n := *h
	n.camadas = append(slices.Clip(h.camadas), c)
	return &n
}

func (h *handler) Handle(ctx context.Context, r slog.Record) error {
	var attrs []slog.Attr
	codigo := ""
	r.Attrs(func(a slog.Attr) bool {
		if codigo == "" {
			codigo = codigoDe(a)
		}
		attrs = append(attrs, limparAttr(a))
		return true
	})
	for i := len(h.camadas) - 1; i >= 0; i-- {
		if c := h.camadas[i]; c.grupo != "" {
			attrs = []slog.Attr{{Key: c.grupo, Value: slog.GroupValue(attrs...)}}
		} else {
			attrs = append(slices.Clone(c.attrs), attrs...)
		}
	}
	if codigo != "" {
		attrs = append(attrs, slog.String(CodigoErro, codigo))
	}
	out := slog.NewRecord(r.Time, r.Level, texto(r.Message), r.PC)
	out.AddAttrs(completar(h.doContexto(ctx), attrs)...)
	return h.base.Handle(ctx, out)
}

// completar junta os campos do contexto aos da chamada. Onde os dois usam o mesmo nome para coisas diferentes (ex.:
// «operacao» com o nome da operação), o do contexto fica com o nome e o da chamada ganha «_detalhe» (ou vira «acao»).
func completar(ctx, chamada []slog.Attr) []slog.Attr {
	tem := map[string]int{}
	for i, a := range chamada {
		tem[a.Key] = i
	}
	out := make([]slog.Attr, 0, len(ctx)+len(chamada))
	for _, c := range ctx {
		i, ok := tem[c.Key]
		switch {
		case !ok:
			out = append(out, c)
		case c.Key == Tipo || c.Key == Area || chamada[i].Value.String() == c.Value.String():
			// a chamada sabe mais (ou diz o mesmo): vale a dela
		default:
			nome := c.Key + "_detalhe"
			if _, temAcao := tem[Acao]; c.Key == Operacao && !temAcao {
				nome = Acao
			}
			chamada[i].Key = nome
			out = append(out, c)
		}
	}
	return append(out, chamada...)
}

func (h *handler) doContexto(ctx context.Context) []slog.Attr {
	if ctx == nil {
		ctx = context.Background()
	}
	m := de(ctx)
	p, ok := authctx.From(ctx)
	if !ok {
		p, _ = observ.Identidade(ctx)
	}
	var out []slog.Attr
	s := func(c, v string) {
		if v != "" {
			out = append(out, slog.String(c, v))
		}
	}
	id := func(c string, v uuid.UUID) {
		if v != uuid.Nil {
			s(c, v.String())
		}
	}
	tipo := m.tipo
	if tipo == "" {
		tipo = "sistema"
	}
	s(Tipo, tipo)
	s(Area, m.area)
	s(Operacao, IDOperacao(ctx))
	s(OperacaoOrigem, m.origem)
	s(Versao, h.versao)
	id(Empresa, p.TenantID)
	id(Loja, p.LojaID)
	if p.Tipo == "" || p.Tipo == "usuario" {
		id(Usuario, p.UserID)
	} else {
		id(Agente, p.AtorID())
	}
	s(Canal, p.Canal)
	s(Aparelho, m.aparelho)
	return out
}

func limpar(attrs []slog.Attr) []slog.Attr {
	out := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		out[i] = limparAttr(a)
	}
	return out
}

func limparAttr(a slog.Attr) (out slog.Attr) {
	defer func() {
		if recover() != nil {
			out = slog.String(a.Key, ilegivel)
		}
	}()
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(limpar(v.Group())...)}
	}
	if a.Key != "" && !Prevista(a.Key) {
		return slog.String(a.Key, omitida)
	}
	switch v.Kind() {
	case slog.KindString:
		s := v.String()
		// endereço de rede é identificador técnico da investigação (limite por IP, ataque), não dado de cadastro
		if a.Key == "ip" || a.Key == "addr" {
			if _, err := netip.ParseAddr(s); err == nil || a.Key == "addr" {
				return slog.String(a.Key, s)
			}
		}
		return slog.String(a.Key, texto(s))
	case slog.KindAny:
		return slog.Attr{Key: a.Key, Value: qualquer(v)}
	}
	return slog.Attr{Key: a.Key, Value: v}
}

// qualquer mascara erros, listas e estruturas; o valor só é trocado por texto quando a máscara muda alguma coisa.
func qualquer(v slog.Value) slog.Value {
	switch x := v.Any().(type) {
	case nil:
		return v
	case uuid.UUID, *uuid.UUID, []uuid.UUID:
		return v
	case error:
		return slog.StringValue(texto(x.Error()))
	}
	bruto, err := json.Marshal(v.Any())
	if err != nil {
		return slog.StringValue(texto(fmt.Sprintf("%+v", v.Any())))
	}
	if limpo := texto(string(bruto)); limpo != string(bruto) {
		return slog.StringValue(limpo)
	}
	return v
}

// texto mascara um texto livre; um UUID sozinho é identificador técnico e fica.
func texto(s string) string {
	if len(s) == 36 && uuid.Validate(s) == nil {
		return s
	}
	return observ.Mascarar(s)
}

// codigoDe tira do erro o código que ajuda a investigar: o SQLSTATE do banco ou o código do problema.
func codigoDe(a slog.Attr) (codigo string) {
	defer func() {
		if recover() != nil {
			codigo = ""
		}
	}()
	err, ok := a.Value.Any().(error)
	if !ok || err == nil {
		return ""
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code
	}
	if e, ok := apperr.As(err); ok {
		return e.Code
	}
	return ""
}
