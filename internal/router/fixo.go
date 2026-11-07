package router

import (
	"context"
	"fmt"
	"strings"
)

// RoteadorFixo implementa as condições experimentais de linha de base (baselines):
// Condição 1: Local Exclusivo (llama-server CPU)
// Condição 2: Nuvem Exclusiva (Groq API)
// Por não realizar inferência nem cálculo complexo para decidir, seu custo de roteamento é zero.
type RoteadorFixo struct {
	destino string
}

// NovoRoteadorFixo cria um roteador estático para o destino informado ("local" ou "nuvem").
func NovoRoteadorFixo(destino string) (*RoteadorFixo, error) {
	d := strings.ToLower(strings.TrimSpace(destino))
	if d != DestinoLocal && d != DestinoNuvem {
		return nil, fmt.Errorf("destino fixo inválido %q: use %q ou %q", destino, DestinoLocal, DestinoNuvem)
	}
	return &RoteadorFixo{destino: d}, nil
}

// NovoRoteadorLocalExclusivo instancia a Condição Experimental 1 (100% Local).
func NovoRoteadorLocalExclusivo() *RoteadorFixo {
	return &RoteadorFixo{destino: DestinoLocal}
}

// NovoRoteadorNuvemExclusiva instancia a Condição Experimental 2 (100% Nuvem).
func NovoRoteadorNuvemExclusiva() *RoteadorFixo {
	return &RoteadorFixo{destino: DestinoNuvem}
}

// Decidir retorna imediatamente o destino fixo configurado com confiança 1.0 e custo zero.
func (r *RoteadorFixo) Decidir(ctx context.Context, prompt string, contextoTokens int) (DecisaoRoteamento, error) {
	if err := ctx.Err(); err != nil {
		return DecisaoRoteamento{}, err
	}

	motivo := fmt.Sprintf("política de roteamento fixo (%s exclusivo)", r.destino)
	return DecisaoRoteamento{
		Destino:     r.destino,
		Confianca:   1.0,
		Motivo:      motivo,
		LatenciaMS:  0,
		TokensGasto: 0,
	}, nil
}
