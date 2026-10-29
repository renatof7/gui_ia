package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"ssdai/internal/calibrar"
	"ssdai/internal/estimar"
	"ssdai/internal/perfil"
)

func main() {
	if err := executar(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "Erro: %v\n", err)
		os.Exit(1)
	}
}

// executar processa os argumentos de linha de comando e despacha para os subcomandos.
func executar(args []string) error {
	// Filtra a flag global --debug se estiver presente antes ou depois do comando
	debug := false
	var argsFiltrados []string
	for _, arg := range args {
		if arg == "--debug" || arg == "-debug" {
			debug = true
		} else {
			argsFiltrados = append(argsFiltrados, arg)
		}
	}

	if len(argsFiltrados) == 0 {
		mostrarAjuda()
		return nil
	}

	comando := argsFiltrados[0]
	subArgs := argsFiltrados[1:]

	switch comando {
	case "calibrar":
		return executarCalibrar(subArgs, debug)
	case "estimar":
		return executarEstimar(subArgs, debug)
	case "ajuda", "-h", "--help":
		mostrarAjuda()
		return nil
	default:
		return fmt.Errorf("comando desconhecido: %q. Execute 'ssdai ajuda' para ver as opções", comando)
	}
}

func mostrarAjuda() {
	fmt.Println("ssdai - Assistente Portátil de Inferência (Local vs Groq)")
	fmt.Println()
	fmt.Println("Uso:")
	fmt.Println("  ssdai calibrar [opções]   Mede a velocidade do llama-server e da Groq")
	fmt.Println("  ssdai estimar [opções]    Estima o tempo de uma tarefa em cada modo")
	fmt.Println("  ssdai ajuda               Exibe esta mensagem de ajuda")
	fmt.Println()
	fmt.Println("Opções globais:")
	fmt.Println("  --debug                   Imprime informações detalhadas e respostas brutas das APIs")
	fmt.Println()
	fmt.Println("Exemplos:")
	fmt.Println("  ssdai calibrar --modelo-local qwen2.5-coder-7b")
	fmt.Println("  ssdai estimar --prompt 2500 --saida 500 --rodadas 3")
}

func executarCalibrar(args []string, debugGlobal bool) error {
	fs := flag.NewFlagSet("calibrar", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	debug := fs.Bool("debug", debugGlobal, "Ativa modo de depuração detalhado")
	modeloLocal := fs.String("modelo-local", calibrar.PadraoModeloLocal, "Nome do modelo local em uso no llama-server")
	modeloGroq := fs.String("modelo-groq", calibrar.PadraoModeloGroq, "Nome do modelo a ser usado na API Groq")
	urlLocal := fs.String("url-local", calibrar.PadraoURLLocal, "URL base do llama-server")
	urlGroq := fs.String("url-groq", calibrar.PadraoURLGroq, "URL da API Groq")
	tamPrompt := fs.Int("prompt", 200, "Quantidade estimada de tokens de prompt para teste")
	tamSaida := fs.Int("saida", 64, "Quantidade de tokens de saída para teste")

	if err := fs.Parse(args); err != nil {
		return err
	}

	opts := calibrar.OpcoesCalibracao{
		URLLocal:      *urlLocal,
		URLGroq:       *urlGroq,
		ModeloLocal:   *modeloLocal,
		ModeloGroq:    *modeloGroq,
		TamanhoPrompt: *tamPrompt,
		TokensSaida:   *tamSaida,
		Debug:         *debug || debugGlobal,
	}

	p, err := calibrar.ExecutarCalibracao(context.Background(), opts)
	if err != nil {
		return err
	}

	fmt.Println("\nCalibração concluída com sucesso!")
	fmt.Printf("Perfil salvo em: %s\n", perfil.CaminhoPerfil())
	fmt.Printf("Local:  Prompt=%.1f tok/s | Geração=%.1f tok/s\n", p.LocalPromptTokensSec, p.LocalGenTokensSec)
	fmt.Printf("Groq:   Prompt=%.1f tok/s | Geração=%.1f tok/s\n", p.GroqPromptTokensSec, p.GroqGenTokensSec)

	return nil
}

func executarEstimar(args []string, debugGlobal bool) error {
	fs := flag.NewFlagSet("estimar", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	promptTokens := fs.Int("prompt", 1000, "Tokens estimados de prompt (entrada)")
	genTokens := fs.Int("saida", 300, "Tokens estimados de resposta (saída)")
	rodadas := fs.Int("rodadas", 1, "Número de rodadas/interações com o modelo")
	_ = fs.Bool("debug", debugGlobal, "Ativa depuração")

	if err := fs.Parse(args); err != nil {
		return err
	}

	p, err := perfil.Carregar()
	if err != nil {
		return err
	}

	resultado, err := estimar.Comparar(p, *promptTokens, *genTokens, *rodadas)
	if err != nil {
		return err
	}

	fmt.Println("=== ESTIMATIVA DE TEMPO ===")
	fmt.Printf("Contexto de entrada: %d tokens | Saída: %d tokens | Rodadas: %d\n\n", resultado.PromptTokens, resultado.GenTokens, resultado.Rodadas)

	fmt.Printf("Modo LOCAL (%s):\n", p.ModeloLocal)
	fmt.Printf("  Tempo estimado: %s\n", estimar.Formatar(resultado.TempoLocal))
	fmt.Printf("  Velocidades:    Prompt=%.1f tok/s | Geração=%.1f tok/s\n\n", p.LocalPromptTokensSec, p.LocalGenTokensSec)

	fmt.Printf("Modo GROQ (%s):\n", p.ModeloGroq)
	fmt.Printf("  Tempo estimado: %s\n", estimar.Formatar(resultado.TempoGroq))
	fmt.Printf("  Velocidades:    Prompt=%.1f tok/s | Geração=%.1f tok/s\n\n", p.GroqPromptTokensSec, p.GroqGenTokensSec)

	if resultado.DiferencaVezes > 1.0 {
		fmt.Printf("Decisão sugerida: %s (cerca de %.1fx mais rápido)\n", resultado.MaisRapido, resultado.DiferencaVezes)
	} else {
		fmt.Printf("Decisão sugerida: %s\n", resultado.MaisRapido)
	}

	return nil
}
