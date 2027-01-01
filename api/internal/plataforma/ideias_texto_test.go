package plataforma

import "testing"

func TestIdeiasNomesDeEmpresas(t *testing.T) {
	nomes := []string{"Empório Serra Azul", "Serra Azul Comércio de Alimentos LTDA", "Irmãos Costa ME", "Oficina Sol S.A.",
		"Matriz", "Loja Centro", "Materiais de Construção LTDA", "AB", "Sol"}
	for entrada, querida := range map[string]string{
		"a Emporio serra azul pediu":                    "a [empresa] pediu",
		"EMPÓRIO  SERRA-AZUL, de novo":                  "[empresa], de novo",
		"razão: Serra Azul Comércio de Alimentos Ltda.": "razão: [empresa].",
		"sem sufixo: serra azul comercio de alimentos":  "sem sufixo: [empresa]",
		"os irmãos costa me pediram":                    "os [empresa] me pediram",
		"Irmaos Costa ME pediu":                         "[empresa] pediu",
		"a oficina sol s/a ligou":                       "a [empresa] ligou",
		"o sol nasce":                                   "o [empresa] nasce",
		"Solicitar no painel solar":                     "Solicitar no painel solar",
		"a matriz e a loja centro":                      "a matriz e a loja centro",
		"venda de materiais de construção":              "venda de materiais de construção",
		"nota da Materiais de Construcao LTDA":          "nota da [empresa]",
		"AB e [empresa] ficam":                          "AB e [empresa] ficam",
	} {
		if got, _ := mascararEmpresas(entrada, nomes); got != querida {
			t.Errorf("mascararEmpresas(%q) = %q, queria %q", entrada, got, querida)
		}
	}
}

func TestIdeiasPreviaPodeSerEnviadaComoFoiMostrada(t *testing.T) {
	nomes := []string{"Empório Serra Azul"}
	p := previaDaIdeia(ideiaLinha{titulo: "Pedido da emporio serra azul #12", texto: "Avisar @joana. CPF 123.456.789-09."}, nomes)
	for _, par := range [][2]string{{p.Titulo, tituloDaIssue(p.Titulo)}, {p.Corpo, corpoDaIssue(p.Corpo)}} {
		if got, msg := conferirEnvio(par[0], par[1], nomes); msg != "" || got != par[0] {
			t.Errorf("a prévia seria recusada ou alterada: %q -> %q (%s)", par[0], got, msg)
		}
	}
}
