package router

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Constantes de destinos válidos para padronização entre as condições experimentais.
const (
	DestinoLocal = "local"
	DestinoNuvem = "nuvem"
)

// Constantes das quatro políticas experimentais da pesquisa de Mestrado.
const (
	PoliticaLocalExclusivo = "local"
	PoliticaNuvemExclusiva = "nuvem"
	PoliticaHeuristica     = "heuristico"
	PoliticaICL            = "icl"
)

// DecisaoRoteamento representa o veredito de encaminhamento emitido por qualquer Router,
// incluindo métricas de custo intrínseco (latência e tokens consumidos pelo próprio roteador).
type DecisaoRoteamento struct {
	Destino     string  `json:"destino"`      // "local" ou "nuvem"
	Confianca   float64 `json:"confianca"`    // 0.0 a 1.0
	Motivo      string  `json:"motivo"`       // justificativa analítica ou gerada via ICL
	LatenciaMS  int64   `json:"latencia_ms"`  // tempo gasto pelo próprio roteador (ms)
	TokensGasto int     `json:"tokens_gasto"` // tokens consumidos pelo próprio roteador
}

// Router define o contrato unificado para todas as condições experimentais de roteamento.
type Router interface {
	Decidir(ctx context.Context, prompt string, contextoTokens int) (DecisaoRoteamento, error)
}

// Validar normaliza e verifica se a decisão de roteamento é consistente.
func (d *DecisaoRoteamento) Validar() error {
	destino := strings.ToLower(strings.TrimSpace(d.Destino))
	switch destino {
	case DestinoLocal, "1", "offline", "llama", "llama-server":
		d.Destino = DestinoLocal
	case DestinoNuvem, "groq", "cloud", "2", "online", "api":
		d.Destino = DestinoNuvem
	default:
		return fmt.Errorf("destino de roteamento inválido: %q (esperado %q ou %q)", d.Destino, DestinoLocal, DestinoNuvem)
	}

	if d.Confianca < 0.0 {
		d.Confianca = 0.0
	} else if d.Confianca > 1.0 {
		d.Confianca = 1.0
	}

	if strings.TrimSpace(d.Motivo) == "" {
		return errors.New("motivo da decisão de roteamento não pode ser vazio")
	}

	return nil
}
