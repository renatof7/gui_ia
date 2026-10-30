package estimar

import (
	"fmt"
	"math"
	"time"

	"ssdai/internal/perfil"
)

// ResultadoEstimativa consolida a comparação de tempo entre execução Local e Groq.
type ResultadoEstimativa struct {
	PromptTokens   int
	GenTokens      int
	Rodadas        int
	TempoLocal     time.Duration
	TempoGroq      time.Duration
	DiferencaVezes float64
	MaisRapido     string
	Velocidades    perfil.PontoCalibracao
	Interpolado    bool
}

// TempoTotal calcula a duração esperada com base na contagem de tokens e velocidade (tokens por segundo).
// O parâmetro rodadas é opcional (padrão = 1), permitindo estimar tarefas iterativas de agentes de código.
func TempoTotal(promptTokens, genTokens int, promptTokensSec, genTokensSec float64, rodadas ...int) time.Duration {
	numRodadas := 1
	if len(rodadas) > 0 && rodadas[0] > 1 {
		numRodadas = rodadas[0]
	}

	if promptTokensSec <= 0 || genTokensSec <= 0 {
		return 0
	}

	segundosPrompt := float64(promptTokens) / promptTokensSec
	segundosGen := float64(genTokens) / genTokensSec
	totalSegundos := (segundosPrompt + segundosGen) * float64(numRodadas)

	return time.Duration(math.Round(totalSegundos * float64(time.Second)))
}

// Formatar converte uma duração em texto legível para o usuário em português.
func Formatar(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}

	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}

	if d < time.Minute {
		seg := float64(d.Milliseconds()) / 1000.0
		return fmt.Sprintf("%.1fs", seg)
	}

	totalSegundos := int64(d.Seconds())
	horas := totalSegundos / 3600
	minutos := (totalSegundos % 3600) / 60
	segundos := totalSegundos % 60

	if horas > 0 {
		return fmt.Sprintf("%dh %02dm %02ds", horas, minutos, segundos)
	}

	return fmt.Sprintf("%dm %02ds", minutos, segundos)
}

// Comparar gera o resultado comparativo entre Local e Groq usando os dados do perfil calibrado.
func Comparar(p *perfil.Perfil, promptTokens, genTokens int, rodadas ...int) (*ResultadoEstimativa, error) {
	if p == nil {
		return nil, fmt.Errorf("perfil não fornecido para estimativa")
	}

	numRodadas := 1
	if len(rodadas) > 0 && rodadas[0] > 1 {
		numRodadas = rodadas[0]
	}

	// Obtém as velocidades via interpolação linear para o contexto solicitado
	ponto := p.Interpolar(promptTokens)

	tempoLocal := TempoTotal(promptTokens, genTokens, ponto.LocalPromptTokensSec, ponto.LocalGenTokensSec, numRodadas)
	tempoGroq := TempoTotal(promptTokens, genTokens, ponto.GroqPromptTokensSec, ponto.GroqGenTokensSec, numRodadas)

	var dif float64
	var maisRapido string

	if tempoGroq > 0 && tempoLocal > 0 {
		if tempoLocal >= tempoGroq {
			dif = float64(tempoLocal) / float64(tempoGroq)
			maisRapido = "GROQ"
		} else {
			dif = float64(tempoGroq) / float64(tempoLocal)
			maisRapido = "LOCAL"
		}
	} else if tempoGroq > 0 {
		maisRapido = "GROQ"
	} else {
		maisRapido = "LOCAL"
	}

	return &ResultadoEstimativa{
		PromptTokens:   promptTokens,
		GenTokens:      genTokens,
		Rodadas:        numRodadas,
		TempoLocal:     tempoLocal,
		TempoGroq:      tempoGroq,
		DiferencaVezes: dif,
		MaisRapido:     maisRapido,
		Velocidades:    ponto,
		Interpolado:    len(p.Pontos) > 1,
	}, nil
}
