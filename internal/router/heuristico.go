package router

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"ssdai/internal/estimar"
	"ssdai/internal/perfil"
)

// OpcoesHeuristicas define os limiares analíticos para a Condição 3 (Roteamento por Regras Predefinidas).
type OpcoesHeuristicas struct {
	// Perfil de hardware calibrado (se nulo, será carregado de config/perfil.json)
	Perfil *perfil.Perfil
	// TokensSaidaPadrao estimados para o cálculo de latência e TPM (padrão: 300)
	TokensSaidaPadrao int
	// RodadasPadrao estimadas para o fluxo agêntico (padrão: 1)
	RodadasPadrao int
	// LimiteLatenciaLocalSeg define até quantos segundos o modo local é aceitável
	// para tarefas simples antes de preferir a nuvem por velocidade (padrão: 15.0s)
	LimiteLatenciaLocalSeg float64
	// LimiteContextoLocal define o teto de tokens de entrada considerado leve para CPU (padrão: 2000)
	LimiteContextoLocal int
}

// RoteadorHeuristico implementa a Condição Experimental 3 (Regras Heurísticas Predefinidas).
// Combina o modelo analítico empírico do ssdai (interpolação de t/s em CPU + limites TPM da nuvem)
// com regras léxicas de complexidade da tarefa agêntica.
type RoteadorHeuristico struct {
	opts OpcoesHeuristicas
}

// NovoRoteadorHeuristico cria uma instância configurada do roteador baseado em regras.
func NovoRoteadorHeuristico(opts OpcoesHeuristicas) *RoteadorHeuristico {
	if opts.TokensSaidaPadrao <= 0 {
		opts.TokensSaidaPadrao = 300
	}
	if opts.RodadasPadrao <= 0 {
		opts.RodadasPadrao = 1
	}
	if opts.LimiteLatenciaLocalSeg <= 0 {
		opts.LimiteLatenciaLocalSeg = 15.0
	}
	if opts.LimiteContextoLocal <= 0 {
		opts.LimiteContextoLocal = 2000
	}
	return &RoteadorHeuristico{opts: opts}
}

// IndiceComplexidade analisa marcadores léxicos do prompt para estimar se a tarefa agêntica
// exige raciocínio multi-etapas / orquestração complexa de ferramentas (score >= 2)
// ou se é uma tarefa direta de extração/formatação/interpretação simples (score < 2).
func IndiceComplexidade(prompt string) (int, []string) {
	lower := strings.ToLower(prompt)
	score := 0
	var sinais []string

	marcadoresComplexos := []struct {
		termo string
		peso  int
		label string
	}{
		{"planej", 2, "planejamento multi-etapas"},
		{"etapa", 1, "execução em etapas"},
		{"passo a passo", 1, "raciocínio encadeado"},
		{"ferramenta", 2, "uso de ferramentas"},
		{"tool", 2, "tool calling"},
		{"function_call", 2, "chamada de função"},
		{"arquitetura", 2, "projeto arquitetural"},
		{"refator", 2, "refatoração complexa"},
		{"projeto", 2, "inspeção de projeto/repositório"},
		{"reposit", 2, "inspeção de repositório"},
		{"arquivos", 2, "leitura de múltiplos arquivos"},
		{"otimiz", 1, "otimização"},
		{"concorr", 2, "concorrência"},
		{"debug", 1, "depuração"},
	}

	for _, m := range marcadoresComplexos {
		if strings.Contains(lower, strings.ToLower(m.termo)) {
			score += m.peso
			sinais = append(sinais, m.label)
		}
	}

	return score, sinais
}

// Decidir avalia o prompt e o tamanho de contexto aplicando regras determinísticas sobre
// complexidade da tarefa, tempo interpolado na CPU e penalidades de Rate Limit (TPM) na nuvem.
func (r *RoteadorHeuristico) Decidir(ctx context.Context, prompt string, contextoTokens int) (DecisaoRoteamento, error) {
	if err := ctx.Err(); err != nil {
		return DecisaoRoteamento{}, err
	}

	inicio := time.Now()

	if contextoTokens <= 0 {
		// Aproximação padrão caso o chamador não informe tokens: ~4 caracteres por token
		contextoTokens = len(prompt) / 4
		if contextoTokens < 50 {
			contextoTokens = 50
		}
	}

	p := r.opts.Perfil
	if p == nil {
		carregado, err := perfil.Carregar()
		if err != nil {
			return DecisaoRoteamento{}, fmt.Errorf("roteador heurístico requer perfil calibrado: %w", err)
		}
		p = carregado
	}

	scoreComplexidade, sinais := IndiceComplexidade(prompt)
	rodadasEstimadas := r.opts.RodadasPadrao
	if scoreComplexidade >= 3 && rodadasEstimadas < 2 {
		rodadasEstimadas = 2
	}

	comp, err := estimar.CompararComOpcoes(p, estimar.OpcoesEstimativa{
		PromptTokens: contextoTokens,
		GenTokens:    r.opts.TokensSaidaPadrao,
		Rodadas:      rodadasEstimadas,
	})
	if err != nil {
		return DecisaoRoteamento{}, fmt.Errorf("falha no cálculo analítico do roteador heurístico: %w", err)
	}

	tempoLocalSeg := comp.TempoLocal.Seconds()
	tempoNuvemSeg := comp.TempoGroqTotal.Seconds()
	estourouRateLimit := comp.AvisoLimite != nil

	var destino, motivo string
	var confianca float64

	switch {
	// Regra 1: Se a nuvem estourar o limite de TPM e ficar mais lenta que o modo local, usa Local
	case estourouRateLimit && tempoLocalSeg <= tempoNuvemSeg:
		destino = DestinoLocal
		confianca = 0.90
		motivo = fmt.Sprintf("estouro de rate limit TPM na nuvem (+%.1fs espera); modo local é mais rápido (%.1fs vs %.1fs)",
			comp.AvisoLimite.TempoEspera.Seconds(), tempoLocalSeg, tempoNuvemSeg)

	// Regra 2: Tarefas agênticas de alta complexidade (planejamento/ferramentas) ou contexto grande vão para a nuvem
	case scoreComplexidade >= 2 || contextoTokens > r.opts.LimiteContextoLocal:
		destino = DestinoNuvem
		confianca = math.Min(0.95, 0.70+float64(scoreComplexidade)*0.05)
		detalheSinais := "contexto extenso"
		if len(sinais) > 0 {
			detalheSinais = strings.Join(sinais, ", ")
		}
		motivo = fmt.Sprintf("tarefa complexa (%s, %d tokens); nuvem estimada em %.1fs vs %.1fs local",
			detalheSinais, contextoTokens, tempoNuvemSeg, tempoLocalSeg)

	// Regra 3: Tarefa simples/curta que executa dentro do limite de latência aceitável na CPU local
	case tempoLocalSeg <= r.opts.LimiteLatenciaLocalSeg:
		destino = DestinoLocal
		confianca = 0.85
		motivo = fmt.Sprintf("tarefa simples (%d tokens) com latência local baixa (%.1fs <= limite %.1fs), economizando quota de nuvem",
			contextoTokens, tempoLocalSeg, r.opts.LimiteLatenciaLocalSeg)

	// Regra 4: Caso padrão por vantagem de velocidade (escolha do mais rápido)
	default:
		if comp.MaisRapido == "LOCAL" {
			destino = DestinoLocal
		} else {
			destino = DestinoNuvem
		}
		confianca = math.Min(0.95, 0.60+(comp.DiferencaVezes-1.0)*0.05)
		motivo = fmt.Sprintf("decisão por velocidade estimada: %s é %.1fx mais rápido (local=%.1fs vs nuvem=%.1fs)",
			destino, comp.DiferencaVezes, tempoLocalSeg, tempoNuvemSeg)
	}

	latenciaMS := time.Since(inicio).Milliseconds()

	return DecisaoRoteamento{
		Destino:     destino,
		Confianca:   math.Round(confianca*100) / 100,
		Motivo:      motivo,
		LatenciaMS:  latenciaMS,
		TokensGasto: 0, // Heurística analítica não consome tokens de LLM
	}, nil
}
