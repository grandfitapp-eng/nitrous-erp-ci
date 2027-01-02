package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"nitrous/api/internal/platform/espera"
)

// Conversa é o que a ponte precisa do T3, sempre na conversa da configuração local.
type Conversa interface {
	// Posicao é a posição do item mais recente da conversa (-1 se vazia).
	Posicao(ctx context.Context) (int, error)
	// Enviar manda a mensagem com a chave contra repetição e devolve a execução, se o T3 a informar.
	Enviar(ctx context.Context, mensagem, chave string) (string, error)
	// Achar procura, depois da posição, a mensagem enviada que contém a marca.
	Achar(ctx context.Context, desde int, marca string) (run string, achou bool, err error)
	// Aguardar faz uma espera pela execução; terminou=false quer dizer que ela continua.
	Aguardar(ctx context.Context, run string) (situacao string, terminou bool, err error)
	// Resposta é a última resposta do assistente na execução.
	Resposta(ctx context.Context, desde int, run string) (string, error)
	Close() error
}

const tetoResposta = 20000

// Ponte busca ordens, confere, entrega e devolve a resposta. Registro recebe só o id da ordem e o que aconteceu: nunca o texto,
// o código, o segredo, o token, a resposta nem o endereço do T3.
type Ponte struct {
	Fila      *Fila
	Cofre     Cofre
	Conectar  func(context.Context) (Conversa, error)
	Registro  io.Writer
	Agora     func() time.Time
	Espera    time.Duration // quanto uma rodada aguarda cada resposta
	Intervalo time.Duration // pausa entre esperas
}

func (p *Ponte) anotar(id, o string) {
	fmt.Fprintf(p.Registro, "%s ordem %s: %s\n", p.Agora().Format(time.RFC3339), id, o)
}

func marca(id string) string { return "[ponte:" + id + "]" }

func mensagem(o Ordem) string {
	return marca(o.ID) + " Ordem do console do Nitrous, com o código conferido neste computador. " +
		"Publicar, apagar, pagar ou enviar mensagem real continua exigindo confirmação aqui no T3.\n\n" + o.Texto
}

// rodada é o estado de uma passagem pela fila; a conexão com o T3 só é aberta se houver o que fazer.
type rodada struct {
	p  *Ponte
	e  *Estado
	cv Conversa
}

func (r *rodada) conversa(ctx context.Context) (Conversa, error) {
	if r.cv == nil {
		cv, err := r.p.Conectar(ctx)
		if err != nil {
			return nil, err
		}
		r.cv = cv
	}
	return r.cv, nil
}

// Rodar faz uma passagem: termina o que ficou pendente e depois trata as ordens novas, da mais antiga para a mais nova.
func (p *Ponte) Rodar(ctx context.Context) error {
	segredo, err := p.Cofre.Segredo()
	if err != nil {
		return err
	}
	e, err := p.Cofre.Carregar()
	if err != nil {
		return err
	}
	r := &rodada{p: p, e: e}
	defer func() {
		if r.cv != nil {
			_ = r.cv.Close()
		}
	}()

	ids := make([]string, 0, len(e.Ordens))
	for id := range e.Ordens {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if err := r.continuar(ctx, id); err != nil {
			return err
		}
	}

	ordens, err := p.Fila.Pendentes(ctx)
	if err != nil {
		return err
	}
	slices.SortStableFunc(ordens, func(a, b Ordem) int { return a.CriadaEm.Compare(b.CriadaEm) })
	for _, o := range ordens {
		if !idValido(o.ID) {
			p.anotar("sem id válido", "ignorada")
			continue
		}
		if e.Ordens[o.ID] != nil { // já vista: nunca é conferida nem enviada de novo
			continue
		}
		if err := r.nova(ctx, segredo, o); err != nil {
			return err
		}
	}
	return nil
}

// nova confere e entrega uma ordem nunca vista. Só devolve erro quando o estado não pôde ser gravado.
func (r *rodada) nova(ctx context.Context, segredo string, o Ordem) error {
	p, e := r.p, r.e
	passo, rec := Conferir(segredo, o, e, p.Agora())
	if rec != nil {
		if rec.ContaErr {
			e.Erros++
			e.Bloqueada = e.Erros >= maxErros
		}
		p.anotar(o.ID, "não entregue ("+rec.Situacao.Estado+")")
		return r.concluir(ctx, o.ID, &Registro{Em: p.Agora()}, rec.Situacao)
	}
	cv, err := r.conversa(ctx)
	if err != nil {
		p.anotar(o.ID, "T3 indisponível, continua pendente")
		return nil
	}
	desde, err := cv.Posicao(ctx)
	if err != nil {
		p.anotar(o.ID, "conversa não pôde ser lida, continua pendente")
		return nil
	}
	reg := &Registro{Fase: faseEnviando, Em: p.Agora(), Desde: desde}
	e.Ordens[o.ID], e.UltimoPasso = reg, passo
	if err := p.Cofre.Salvar(e); err != nil { // sem gravar, não envia
		return err
	}
	run, err := cv.Enviar(ctx, mensagem(o), "ponte-"+o.ID)
	if err != nil {
		p.anotar(o.ID, "envio sem confirmação, conferindo a conversa")
		return r.continuar(ctx, o.ID)
	}
	reg.Fase, reg.Run = faseEntregue, run
	if err := p.Cofre.Salvar(e); err != nil {
		return err
	}
	p.anotar(o.ID, "entregue")
	return r.continuar(ctx, o.ID)
}

// continuar leva uma ordem já gravada até o fim, sem nunca reenviar.
func (r *rodada) continuar(ctx context.Context, id string) error {
	p := r.p
	reg := r.e.Ordens[id]
	if reg.Fase == faseConcluida {
		if reg.Publicada {
			return nil
		}
		return r.concluir(ctx, id, reg, reg.Situacao)
	}
	cv, err := r.conversa(ctx)
	if err != nil {
		p.anotar(id, "T3 indisponível, aguardando")
		return nil
	}
	if reg.Fase == faseEnviando || reg.Run == "" {
		run, achou, err := cv.Achar(ctx, reg.Desde, marca(id))
		switch {
		case err != nil:
			p.anotar(id, "conversa não pôde ser lida, aguardando")
			return nil
		case !achou:
			p.anotar(id, "entrega incerta, não será reenviada")
			return r.concluir(ctx, id, reg, Situacao{Estado: SituacaoIncerta, Texto: "Não foi possível confirmar a entrega. Confira a conversa no T3 antes de repetir a ordem."})
		}
		reg.Fase, reg.Run = faseEntregue, run
		if err := p.Cofre.Salvar(r.e); err != nil {
			return err
		}
		if run == "" {
			return nil
		}
	}
	if !reg.AvisoEntregue && p.Fila.Publicar(ctx, id, Situacao{Estado: SituacaoEntregue}) == nil {
		reg.AvisoEntregue = true
		if err := p.Cofre.Salvar(r.e); err != nil {
			return err
		}
	}
	fim := p.Agora().Add(p.Espera)
	for {
		situacao, terminou, err := cv.Aguardar(ctx, reg.Run)
		if err != nil {
			p.anotar(id, "sem resposta do T3, aguardando")
			return nil
		}
		if terminou {
			texto, err := cv.Resposta(ctx, reg.Desde, reg.Run)
			if err != nil {
				p.anotar(id, "resposta não pôde ser lida, aguardando")
				return nil
			}
			s := Situacao{Estado: SituacaoRespondida, Texto: cortar(texto, tetoResposta)}
			if situacao != "completed" {
				s = Situacao{Estado: SituacaoIncerta, Texto: "A execução no T3 não terminou normalmente. Confira a conversa."}
			}
			p.anotar(id, s.Estado)
			return r.concluir(ctx, id, reg, s)
		}
		if !p.Agora().Before(fim) {
			p.anotar(id, "resposta ainda não terminou, aguardando")
			return nil
		}
		if err := espera.Dormir(ctx, p.Intervalo); err != nil {
			return err
		}
	}
}

// concluir grava o desfecho antes de publicar: se a fila estiver fora, a publicação é repetida na rodada seguinte.
func (r *rodada) concluir(ctx context.Context, id string, reg *Registro, s Situacao) error {
	reg.Fase, reg.Situacao = faseConcluida, s
	r.e.Ordens[id] = reg
	if err := r.p.Cofre.Salvar(r.e); err != nil {
		return err
	}
	if err := r.p.Fila.Publicar(ctx, id, s); err != nil {
		r.p.anotar(id, "situação não publicada, nova tentativa depois")
		return nil
	}
	reg.Publicada, reg.Situacao.Texto = true, "" // a resposta não fica guardada depois de publicada
	return r.p.Cofre.Salvar(r.e)
}

func cortar(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	if c := []rune(s); len(c) > max {
		return string(c[:max])
	}
	return s
}

// Servir repete as rodadas até o contexto acabar.
func (p *Ponte) Servir(ctx context.Context, cada time.Duration) error {
	for {
		if err := p.Rodar(ctx); err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintf(p.Registro, "%s rodada interrompida: %v\n", p.Agora().Format(time.RFC3339), err)
		}
		if err := espera.Dormir(ctx, cada); err != nil {
			return nil
		}
	}
}
