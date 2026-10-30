package estimar

import (
	"fmt"
	"math"
	"time"

	"ssdai/internal/perfil"
)

// InfoLimiteAviso contém detalhes de espera caso a tarefa exceda os limites do Groq.
type InfoLimiteAviso struct {
	LimiteTokensMin  int
	TokensExcedentes int
	TempoEspera      time.Duration
	MensagemAviso    string
}

// OpcoesEstimativa contém os parâmetros para o cálculo da estimativa.
type OpcoesEstimativa struct {
	PromptTokens int
	GenTokens    int
	Rodadas      int
	TipoTarefa   string // Ex: 'refatoracao', 'bugfix', etc.
}

// InfoAjusteHistorico contém informações de calibração automática com base no histórico.
type InfoAjusteHistorico struct {
	TipoTarefa            string
	TotalRegistros        int
	AjustadoPeloHistorico bool
	GenTokensOriginal     int
	RodadasOriginal       int
	DesvioMedioPct        float64
}

// ResultadoEstimativa consolida a comparação de tempo entre execução Local e Groq.
type ResultadoEstimativa struct {
	PromptTokens   int
	GenTokens      int
	Rodadas        int
	TempoLocal     time.Duration
	TempoGroq      time.Duration
	TempoGroqTotal time.Duration // Inclui tempo de espera por rate limit, se houver
	DiferencaVezes float64
	MaisRapido     string
	Velocidades    perfil.PontoCalibracao
	Interpolado    bool
	AvisoLimite    *InfoLimiteAviso
	HistoricoInfo  *InfoAjusteHistorico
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

// CompararComOpcoes gera a estimativa considerando as opções completas (incluindo tipo e ajuste por histórico).
func CompararComOpcoes(p *perfil.Perfil, opts OpcoesEstimativa) (*ResultadoEstimativa, error) {
	if p == nil {
		return nil, fmt.Errorf("perfil não fornecido para estimativa")
	}

	promptTokens := opts.PromptTokens
	genTokens := opts.GenTokens
	numRodadas := opts.Rodadas
	if numRodadas <= 0 {
		numRodadas = 1
	}

	var histInfo *InfoAjusteHistorico
	if opts.TipoTarefa != "" {
		ajuste, err := perfil.ObterAjusteHistorico(opts.TipoTarefa)
		if err == nil && ajuste != nil {
			histInfo = &InfoAjusteHistorico{
				TipoTarefa:        opts.TipoTarefa,
				TotalRegistros:    ajuste.TotalRegistros,
				GenTokensOriginal: genTokens,
				RodadasOriginal:   numRodadas,
				DesvioMedioPct:    ajuste.DesvioMedioPct,
			}
			// Com 3 ou mais registros do mesmo tipo, ajusta saída e rodadas pela média real
			if ajuste.TotalRegistros >= 3 {
				histInfo.AjustadoPeloHistorico = true
				if ajuste.MediaGenTokens > 0 {
					genTokens = ajuste.MediaGenTokens
				}
				if ajuste.MediaRodadas > 0 {
					numRodadas = ajuste.MediaRodadas
				}
			}
		}
	}

	// Obtém as velocidades via interpolação linear para o contexto solicitado
	ponto := p.Interpolar(promptTokens)

	tempoLocal := TempoTotal(promptTokens, genTokens, ponto.LocalPromptTokensSec, ponto.LocalGenTokensSec, numRodadas)
	tempoGroq := TempoTotal(promptTokens, genTokens, ponto.GroqPromptTokensSec, ponto.GroqGenTokensSec, numRodadas)
	tempoGroqTotal := tempoGroq

	// Verificação de limites de taxa (Rate Limit) do Groq (tokens por minuto)
	var avisoLimite *InfoLimiteAviso
	limites, _ := perfil.CarregarLimites()
	if limites != nil {
		if lim, ok := limites.ObterLimiteModelo(p.ModeloGroq); ok && lim.TokensPorMinuto > 0 {
			tokensTotais := (promptTokens + genTokens) * numRodadas
			if tokensTotais > lim.TokensPorMinuto {
				tokensExcedentes := tokensTotais - lim.TokensPorMinuto
				janelasEspera := int(math.Ceil(float64(tokensExcedentes) / float64(lim.TokensPorMinuto)))
				tempoEspera := time.Duration(janelasEspera) * time.Minute

				tempoGroqTotal += tempoEspera
				avisoLimite = &InfoLimiteAviso{
					LimiteTokensMin:  lim.TokensPorMinuto,
					TokensExcedentes: tokensExcedentes,
					TempoEspera:      tempoEspera,
					MensagemAviso: fmt.Sprintf("Atenção: A tarefa consome %d tokens, estourando o limite de %d tokens/min da Groq. Espera de +%s adicionada.",
						tokensTotais, lim.TokensPorMinuto, Formatar(tempoEspera)),
				}
			}
		}
	}

	var dif float64
	var maisRapido string

	if tempoGroqTotal > 0 && tempoLocal > 0 {
		if tempoLocal >= tempoGroqTotal {
			dif = float64(tempoLocal) / float64(tempoGroqTotal)
			maisRapido = "GROQ"
		} else {
			dif = float64(tempoGroqTotal) / float64(tempoLocal)
			maisRapido = "LOCAL"
		}
	} else if tempoGroqTotal > 0 {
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
		TempoGroqTotal: tempoGroqTotal,
		DiferencaVezes: dif,
		MaisRapido:     maisRapido,
		Velocidades:    ponto,
		Interpolado:    len(p.Pontos) > 1,
		AvisoLimite:    avisoLimite,
		HistoricoInfo:  histInfo,
	}, nil
}

// Comparar mantém a assinatura original para chamadas simples sem tipo de tarefa.
func Comparar(p *perfil.Perfil, promptTokens, genTokens int, rodadas ...int) (*ResultadoEstimativa, error) {
	numRodadas := 1
	if len(rodadas) > 0 && rodadas[0] > 1 {
		numRodadas = rodadas[0]
	}
	return CompararComOpcoes(p, OpcoesEstimativa{
		PromptTokens: promptTokens,
		GenTokens:    genTokens,
		Rodadas:      numRodadas,
	})
}
