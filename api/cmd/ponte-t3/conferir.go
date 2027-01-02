package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"nitrous/api/internal/platform/storage"
	"nitrous/api/internal/platform/totp"
)

const (
	tetoTexto     = 2000
	validade      = 12 * time.Hour
	folgaRelogio  = time.Minute
	maxErros      = 5
	arquivoEstado = "estado.json"
	arquivoTOTP   = "segredo-totp"
	arquivoToken  = "token-t3"
)

// Fases de uma ordem no arquivo de estado.
const (
	faseEnviando  = "enviando" // gravada antes de enviar: daqui em diante a ordem nunca é reenviada
	faseEntregue  = "entregue" // está na conversa; falta a resposta
	faseConcluida = "concluida"
)

// Registro é o que a ponte guarda de cada ordem. O texto e o código da ordem nunca são gravados.
type Registro struct {
	Fase          string    `json:"fase"`
	Em            time.Time `json:"em"`
	Desde         int       `json:"desde"`         // última posição da conversa antes do envio
	Run           string    `json:"run,omitempty"` // execução do T3 que recebeu a ordem
	Situacao      Situacao  `json:"situacao"`      // situação a publicar (fase concluida)
	Publicada     bool      `json:"publicada"`
	AvisoEntregue bool      `json:"aviso_entregue,omitempty"`
}

// Estado é o arquivo local que impede entregar duas vezes e usar um código duas vezes.
type Estado struct {
	UltimoPasso int64                `json:"ultimo_passo"`
	Erros       int                  `json:"erros"`
	Bloqueada   bool                 `json:"bloqueada"`
	Ordens      map[string]*Registro `json:"ordens"`
}

// Cofre é a pasta local da ponte (0700, arquivos 0600). A gravação é a do armazenamento em disco do sistema: arquivo novo 0600 e
// troca atômica.
type Cofre struct{ Pasta string }

func (c Cofre) gravar(nome string, dados []byte) error {
	return storage.Disk{Dir: c.Pasta}.PutStream(context.Background(), nome, bytes.NewReader(dados))
}

// lerSecreto lê um arquivo que só o dono pode ler.
func lerSecreto(caminho string) (string, error) {
	info, err := os.Stat(caminho)
	if err != nil {
		return "", fmt.Errorf("arquivo %s: %w", filepath.Base(caminho), errors.Unwrap(err))
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("arquivo %s: outras contas do computador podem ler; use a permissão 0600", filepath.Base(caminho))
	}
	b, err := os.ReadFile(caminho)
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", fmt.Errorf("arquivo %s está vazio", filepath.Base(caminho))
	}
	return v, nil
}

func (c Cofre) Segredo() (string, error) { return lerSecreto(filepath.Join(c.Pasta, arquivoTOTP)) }

// Cadastrar sorteia o segredo do autenticador. Um cadastro novo zera o bloqueio, mas mantém as ordens já vistas.
func (c Cofre) Cadastrar(substituir bool) (string, error) {
	if _, err := os.Stat(filepath.Join(c.Pasta, arquivoTOTP)); err == nil && !substituir {
		return "", errors.New("já existe um código cadastrado; use --substituir para trocar")
	}
	e, err := c.Carregar()
	if errors.Is(err, fs.ErrNotExist) {
		e, err = &Estado{Ordens: map[string]*Registro{}}, nil
	}
	if err != nil {
		return "", err
	}
	segredo, err := totp.NovoSegredo()
	if err != nil {
		return "", err
	}
	e.Erros, e.Bloqueada = 0, false
	if err := c.Salvar(e); err != nil {
		return "", err
	}
	return segredo, c.gravar(arquivoTOTP, []byte(segredo))
}

// Carregar lê o estado. Arquivo ausente ou ilegível é erro: sem saber o que já foi entregue, a ponte não entrega nada.
func (c Cofre) Carregar() (*Estado, error) {
	b, err := os.ReadFile(filepath.Join(c.Pasta, arquivoEstado))
	if err != nil {
		return nil, err
	}
	var e Estado
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, errors.New("o arquivo de estado está danificado")
	}
	if e.Ordens == nil {
		e.Ordens = map[string]*Registro{}
	}
	return &e, nil
}

func (c Cofre) Salvar(e *Estado) error {
	b, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	return c.gravar(arquivoEstado, b)
}

var reID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func idValido(id string) bool { return reID.MatchString(id) }

// Recusa é o motivo de não entregar uma ordem.
type Recusa struct {
	Situacao Situacao
	ContaErr bool // código errado ou repetido
}

func recusa(estado, texto string) *Recusa {
	return &Recusa{Situacao: Situacao{Estado: estado, Texto: texto}}
}

// Conferir decide se a ordem pode ser entregue e devolve o passo do código. Não altera o estado. O código é conferido contra o
// horário de criação da ordem, e cada passo precisa ser maior que o último usado.
func Conferir(segredo string, o Ordem, e *Estado, agora time.Time) (int64, *Recusa) {
	if e.Bloqueada {
		return 0, recusa(SituacaoRecusada, "Ponte bloqueada por código errado. Desbloqueie no computador.")
	}
	if a := strings.TrimSpace(string(o.Anexos)); a != "" && a != "null" && a != "[]" {
		return 0, recusa(SituacaoRecusada, "A ponte não aceita anexos.")
	}
	if !utf8.ValidString(o.Texto) || strings.TrimSpace(o.Texto) == "" || utf8.RuneCountInString(o.Texto) > tetoTexto ||
		strings.IndexFunc(o.Texto, proibido) >= 0 {
		return 0, recusa(SituacaoRecusada, "Texto vazio, maior que 2.000 caracteres ou com caracteres de controle.")
	}
	if o.CriadaEm.IsZero() || o.CriadaEm.After(agora.Add(folgaRelogio)) {
		return 0, recusa(SituacaoRecusada, "Data de criação ausente ou no futuro.")
	}
	if agora.Sub(o.CriadaEm) > validade {
		return 0, recusa(SituacaoExpirada, "Ordem com mais de 12 horas.")
	}
	passo, ok := totp.Conferir(segredo, o.Codigo, o.CriadaEm)
	if !ok {
		return 0, &Recusa{Situacao: Situacao{Estado: SituacaoRecusada, Texto: "Código do autenticador incorreto."}, ContaErr: true}
	}
	if passo <= e.UltimoPasso {
		return 0, &Recusa{Situacao: Situacao{Estado: SituacaoRecusada, Texto: "Código do autenticador já utilizado. Gere um novo."}, ContaErr: true}
	}
	return passo, nil
}

// proibido recusa caracteres de controle e de formato (inclusive os que invertem a direção do texto e escondem o que se lê).
func proibido(r rune) bool {
	return r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r))
}
