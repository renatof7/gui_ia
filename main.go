package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ssdai/internal/benchmark"
	"ssdai/internal/calibrar"
	"ssdai/internal/estimar"
	"ssdai/internal/iniciar"
	"ssdai/internal/perfil"
	"ssdai/internal/proxy"
	"ssdai/internal/router"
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
	case "iniciar":
		return executarIniciar(subArgs, debug)
	case "registrar":
		return executarRegistrar(subArgs, debug)
	case "rotear":
		return executarRotear(subArgs, debug)
	case "proxy":
		return executarProxy(subArgs, debug)
	case "benchmark":
		return executarBenchmark(subArgs, debug)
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
	fmt.Println("  ssdai iniciar [opções]    Abre menu de decisão e executa o OpenCode")
	fmt.Println("  ssdai registrar [opções]  Registra o tempo real de uma tarefa no histórico")
	fmt.Println("  ssdai rotear [opções]     Decide o roteamento (local|nuvem|heuristico|icl)")
	fmt.Println("  ssdai proxy [opções]      Inicia o Proxy HTTP OpenAI-Compatible com roteador dinâmico")
	fmt.Println("  ssdai benchmark [opções]  Executa o motor de benchmark experimental (condições 1..4)")
	fmt.Println("  ssdai ajuda               Exibe esta mensagem de ajuda")
	fmt.Println()
	fmt.Println("Opções de calibração:")
	fmt.Println("  --tamanhos N,N,N          Mede múltiplos contextos (ex: 1000,4000,8000)")
	fmt.Println("  --modelo-local NOME       Modelo no llama-server")
	fmt.Println("  --modelo-groq NOME        Modelo na Groq")
	fmt.Println()
	fmt.Println("Opções de estimar:")
	fmt.Println("  --prompt N                Tokens estimados de prompt (padrão: 1000)")
	fmt.Println("  --saida N                 Tokens estimados de saída (padrão: 300)")
	fmt.Println("  --rodadas N               Número de rodadas iterativas (padrão: 1)")
	fmt.Println("  --tipo NOME               Tipo de tarefa (ex: bugfix, refatoracao, testes)")
	fmt.Println()
	fmt.Println("Opções de iniciar:")
	fmt.Println("  --prompt N                Tokens estimados de prompt (padrão: 1000)")
	fmt.Println("  --saida N                 Tokens estimados de saída (padrão: 300)")
	fmt.Println("  --rodadas N               Número de rodadas iterativas (padrão: 1)")
	fmt.Println("  --tipo NOME               Tipo de tarefa")
	fmt.Println("  --modo local|groq         Escolhe diretamente o provedor sem menu")
	fmt.Println()
	fmt.Println("Opções globais:")
	fmt.Println("  --debug                   Imprime informações detalhadas e respostas brutas das APIs")
	fmt.Println()
	fmt.Println("Exemplos:")
	fmt.Println("  ssdai calibrar --tamanhos 1000,4000,8000")
	fmt.Println("  ssdai estimar --prompt 2500 --tipo bugfix")
	fmt.Println("  ssdai registrar --tipo bugfix --modo local --tempo 45s")
	fmt.Println("  ssdai iniciar --prompt 2000")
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
	tamanhosStr := fs.String("tamanhos", "", "Lista de tamanhos de contexto separados por vírgula (ex: 1000,4000,8000)")
	tamSaida := fs.Int("saida", 64, "Quantidade de tokens de saída para teste")

	if err := fs.Parse(args); err != nil {
		return err
	}

	var tamanhos []int
	if *tamanhosStr != "" {
		partes := strings.Split(*tamanhosStr, ",")
		for _, p := range partes {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			val, err := strconv.Atoi(p)
			if err != nil || val <= 0 {
				return fmt.Errorf("tamanho de contexto inválido: %q (deve ser um número inteiro positivo)", p)
			}
			tamanhos = append(tamanhos, val)
		}
	}

	ctx := context.Background()

	// Se o modelo local não foi informado por flag, lê de config/local.json
	if *modeloLocal == calibrar.PadraoModeloLocal {
		if cfgLocal, err := perfil.CarregarConfigLocal(); err == nil && cfgLocal.Modelo != "" {
			*modeloLocal = filepath.Base(cfgLocal.Modelo)
		}
	}

	// Se estiver usando a URL local padrão e o llama-server não estiver rodando, inicia automaticamente
	if *urlLocal == calibrar.PadraoURLLocal {
		gerenciador, err := iniciar.IniciarLlamaServerSeNecessario(ctx, nil)
		if err != nil {
			return fmt.Errorf("falha ao iniciar llama-server para calibração: %w", err)
		}
		defer gerenciador.Encerrar()
	}

	opts := calibrar.OpcoesCalibracao{
		URLLocal:      *urlLocal,
		URLGroq:       *urlGroq,
		ModeloLocal:   *modeloLocal,
		ModeloGroq:    *modeloGroq,
		TamanhoPrompt: *tamPrompt,
		Tamanhos:      tamanhos,
		TokensSaida:   *tamSaida,
		Debug:         *debug || debugGlobal,
	}

	p, err := calibrar.ExecutarCalibracao(ctx, opts)
	if err != nil {
		return err
	}

	fmt.Println("\nCalibração concluída com sucesso!")
	fmt.Printf("Perfil salvo em: %s\n", perfil.CaminhoPerfil())
	if len(p.Pontos) > 1 {
		fmt.Printf("Pontos calibrados (%d contextos):\n", len(p.Pontos))
		for _, pt := range p.Pontos {
			fmt.Printf("  Contexto %5d tok | Local: %5.1f prompt, %4.1f gen | Groq: %6.1f prompt, %5.1f gen (tok/s)\n",
				pt.TamanhoContexto, pt.LocalPromptTokensSec, pt.LocalGenTokensSec, pt.GroqPromptTokensSec, pt.GroqGenTokensSec)
		}
	} else {
		fmt.Printf("Local:  Prompt=%.1f tok/s | Geração=%.1f tok/s\n", p.LocalPromptTokensSec, p.LocalGenTokensSec)
		fmt.Printf("Groq:   Prompt=%.1f tok/s | Geração=%.1f tok/s\n", p.GroqPromptTokensSec, p.GroqGenTokensSec)
	}

	return nil
}

func executarEstimar(args []string, debugGlobal bool) error {
	fs := flag.NewFlagSet("estimar", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	promptTokens := fs.Int("prompt", 1000, "Tokens estimados de prompt (entrada)")
	genTokens := fs.Int("saida", 300, "Tokens estimados de resposta (saída)")
	rodadas := fs.Int("rodadas", 1, "Número de rodadas/interações com o modelo")
	tipoTarefa := fs.String("tipo", "", "Tipo de tarefa para ajuste automático pelo histórico (ex: bugfix, refatoracao)")
	_ = fs.Bool("debug", debugGlobal, "Ativa depuração")

	if err := fs.Parse(args); err != nil {
		return err
	}

	p, err := perfil.Carregar()
	if err != nil {
		return err
	}

	opts := estimar.OpcoesEstimativa{
		PromptTokens: *promptTokens,
		GenTokens:    *genTokens,
		Rodadas:      *rodadas,
		TipoTarefa:   *tipoTarefa,
	}

	resultado, err := estimar.CompararComOpcoes(p, opts)
	if err != nil {
		return err
	}

	fmt.Println("=== ESTIMATIVA DE TEMPO ===")
	if resultado.HistoricoInfo != nil {
		if resultado.HistoricoInfo.AjustadoPeloHistorico {
			fmt.Printf("Ajuste por histórico (%d execuções de %q): saída=%d tok | rodadas=%d (desvio médio histórico: %+.1f%%)\n",
				resultado.HistoricoInfo.TotalRegistros, resultado.HistoricoInfo.TipoTarefa, resultado.GenTokens, resultado.Rodadas, resultado.HistoricoInfo.DesvioMedioPct)
		} else {
			fmt.Printf("Histórico para %q: %d execuções (mínimo de 3 para ajuste automático)\n",
				resultado.HistoricoInfo.TipoTarefa, resultado.HistoricoInfo.TotalRegistros)
		}
	}

	if resultado.Interpolado {
		fmt.Printf("Contexto de entrada: %d tokens (interpolado) | Saída: %d tokens | Rodadas: %d\n\n", resultado.PromptTokens, resultado.GenTokens, resultado.Rodadas)
	} else {
		fmt.Printf("Contexto de entrada: %d tokens | Saída: %d tokens | Rodadas: %d\n\n", resultado.PromptTokens, resultado.GenTokens, resultado.Rodadas)
	}

	fmt.Printf("Modo LOCAL (%s):\n", p.ModeloLocal)
	fmt.Printf("  Tempo estimado: %s\n", estimar.Formatar(resultado.TempoLocal))
	fmt.Printf("  Velocidades:    Prompt=%.1f tok/s | Geração=%.1f tok/s\n\n", resultado.Velocidades.LocalPromptTokensSec, resultado.Velocidades.LocalGenTokensSec)

	fmt.Printf("Modo GROQ (%s):\n", p.ModeloGroq)
	if resultado.AvisoLimite != nil {
		fmt.Printf("  Tempo de inferência: %s\n", estimar.Formatar(resultado.TempoGroq))
		fmt.Printf("  Tempo de espera (limite): +%s\n", estimar.Formatar(resultado.AvisoLimite.TempoEspera))
		fmt.Printf("  Tempo total esperado:     %s\n", estimar.Formatar(resultado.TempoGroqTotal))
		fmt.Printf("  Aviso: %s\n", resultado.AvisoLimite.MensagemAviso)
	} else {
		fmt.Printf("  Tempo estimado: %s\n", estimar.Formatar(resultado.TempoGroq))
	}
	fmt.Printf("  Velocidades:    Prompt=%.1f tok/s | Geração=%.1f tok/s\n\n", resultado.Velocidades.GroqPromptTokensSec, resultado.Velocidades.GroqGenTokensSec)

	if resultado.DiferencaVezes > 1.0 {
		fmt.Printf("Decisão sugerida: %s (cerca de %.1fx mais rápido)\n", resultado.MaisRapido, resultado.DiferencaVezes)
	} else {
		fmt.Printf("Decisão sugerida: %s\n", resultado.MaisRapido)
	}

	return nil
}

func executarIniciar(args []string, debugGlobal bool) error {
	fs := flag.NewFlagSet("iniciar", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	promptTokens := fs.Int("prompt", 1000, "Tokens estimados de prompt (entrada)")
	genTokens := fs.Int("saida", 300, "Tokens estimados de resposta (saída)")
	rodadas := fs.Int("rodadas", 1, "Número de rodadas/interações com o modelo")
	modoEscolhido := fs.String("modo", "", "Escolhe o modo diretamente ('local' ou 'groq')")
	_ = fs.Bool("debug", debugGlobal, "Ativa modo depuração")

	if err := fs.Parse(args); err != nil {
		return err
	}

	p, err := perfil.Carregar()
	if err != nil {
		return err
	}

	// 1. Apresenta a estimativa antes de perguntar ao usuário
	resultado, err := estimar.Comparar(p, *promptTokens, *genTokens, *rodadas)
	if err != nil {
		return err
	}

	fmt.Println("=== ESTIMATIVA DA TAREFA ===")
	fmt.Printf("Contexto: %d tokens | Saída: %d tokens | Rodadas: %d\n\n", resultado.PromptTokens, resultado.GenTokens, resultado.Rodadas)
	fmt.Printf("  [1] LOCAL (%s): %s\n", p.ModeloLocal, estimar.Formatar(resultado.TempoLocal))

	if resultado.AvisoLimite != nil {
		fmt.Printf("  [2] GROQ  (%s): %s (+%s espera rate limit)\n", p.ModeloGroq, estimar.Formatar(resultado.TempoGroqTotal), estimar.Formatar(resultado.AvisoLimite.TempoEspera))
	} else {
		fmt.Printf("  [2] GROQ  (%s): %s\n", p.ModeloGroq, estimar.Formatar(resultado.TempoGroq))
	}

	if resultado.DiferencaVezes > 1.0 {
		fmt.Printf("\nSugestão: %s (cerca de %.1fx mais rápido)\n", resultado.MaisRapido, resultado.DiferencaVezes)
	}
	fmt.Println()

	// 2. Teste de conectividade com fallback automático
	temInternet := iniciar.TestarInternet()
	if !temInternet {
		fmt.Println("Aviso: Sem conexão com a internet detectada.")
		fmt.Println("-> Ativando fallback automático para modo LOCAL.")
		*modoEscolhido = "local"
	}

	// 3. Seleção do modo (interativa ou por flag)
	modo := strings.ToUpper(strings.TrimSpace(*modoEscolhido))
	if modo == "" {
		fmt.Print("Escolha o modo de execução: [1] Local  [2] Groq (Enter para sugerido): ")
		var entrada string
		_, _ = fmt.Scanln(&entrada)
		entrada = strings.TrimSpace(entrada)

		switch entrada {
		case "1", "local", "LOCAL":
			modo = "LOCAL"
		case "2", "groq", "GROQ":
			modo = "GROQ"
		case "":
			modo = resultado.MaisRapido
		default:
			return fmt.Errorf("opção inválida: %q", entrada)
		}
	}

	if modo == "1" {
		modo = "LOCAL"
	} else if modo == "2" {
		modo = "GROQ"
	}

	// 4. Execução do provedor selecionado
	ctx := context.Background()
	var procLlama *iniciar.GerenciadorProcesso

	if modo == "LOCAL" {
		// Se o llama-server não responder, inicia bin\llama-server.exe como filho
		gerenciador, err := iniciar.IniciarLlamaServerSeNecessario(ctx, nil)
		if err != nil {
			return fmt.Errorf("falha ao preparar llama-server local: %w", err)
		}
		procLlama = gerenciador
		defer procLlama.Encerrar()

		// Executa OpenCode apontando para localhost
		return iniciar.IniciarOpenCode(ctx, "LOCAL", p.ModeloLocal)
	} else if modo == "GROQ" {
		// Modo Groq: exige chave de API
		apiKey := os.Getenv("GROQ_API_KEY")
		if apiKey == "" {
			return fmt.Errorf("chave da API do Groq ausente: defina a variável de ambiente GROQ_API_KEY")
		}
		if !temInternet {
			return fmt.Errorf("impossível usar modo Groq sem acesso à internet")
		}

		return iniciar.IniciarOpenCode(ctx, "GROQ", p.ModeloGroq)
	}

	return fmt.Errorf("modo desconhecido: %s", modo)
}

func executarRegistrar(args []string, debugGlobal bool) error {
	fs := flag.NewFlagSet("registrar", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	tipo := fs.String("tipo", "", "Tipo da tarefa (ex: bugfix, refatoracao, testes, novo_recurso)")
	modo := fs.String("modo", "", "Modo utilizado ('local' ou 'groq')")
	tempoStr := fs.String("tempo", "", "Tempo real gasto (ex: 45s, 1m30s, 2m)")
	promptTokens := fs.Int("prompt", 0, "Tokens de entrada (opcional)")
	saidaTokens := fs.Int("saida", 0, "Tokens de saída (opcional)")
	rodadas := fs.Int("rodadas", 1, "Número de rodadas iterativas realizadas (opcional)")
	_ = fs.Bool("debug", debugGlobal, "Ativa modo depuração")

	if err := fs.Parse(args); err != nil {
		return err
	}

	tipoEscolhido := strings.TrimSpace(*tipo)
	modoEscolhido := strings.ToUpper(strings.TrimSpace(*modo))
	duracaoStr := strings.TrimSpace(*tempoStr)

	// Se não informados por flag, pergunta interativamente ao usuário
	if tipoEscolhido == "" {
		fmt.Print("Tipo da tarefa (ex: bugfix, refatoracao, testes, novo_recurso): ")
		_, _ = fmt.Scanln(&tipoEscolhido)
		tipoEscolhido = strings.TrimSpace(tipoEscolhido)
	}

	if modoEscolhido == "" {
		fmt.Print("Modo utilizado ([1] Local  [2] Groq): ")
		var entradaModo string
		_, _ = fmt.Scanln(&entradaModo)
		entradaModo = strings.TrimSpace(entradaModo)
		if entradaModo == "1" || strings.EqualFold(entradaModo, "local") {
			modoEscolhido = "LOCAL"
		} else if entradaModo == "2" || strings.EqualFold(entradaModo, "groq") {
			modoEscolhido = "GROQ"
		}
	} else if modoEscolhido == "1" {
		modoEscolhido = "LOCAL"
	} else if modoEscolhido == "2" {
		modoEscolhido = "GROQ"
	}

	if duracaoStr == "" {
		fmt.Print("Tempo real gasto (ex: 35s, 1m20s, 2m): ")
		_, _ = fmt.Scanln(&duracaoStr)
		duracaoStr = strings.TrimSpace(duracaoStr)
	}

	duracaoReal, err := time.ParseDuration(duracaoStr)
	if err != nil {
		// Tenta interpretar número puro como segundos
		if segs, errSeg := strconv.ParseFloat(duracaoStr, 64); errSeg == nil && segs > 0 {
			duracaoReal = time.Duration(segs * float64(time.Second))
		} else {
			return fmt.Errorf("formato de tempo inválido %q (use ex: 45s, 1m30s): %w", duracaoStr, err)
		}
	}

	// Se houver perfil salvo, calcula a estimativa teórica que teria sido feita para medir o desvio
	var tempoEstimado time.Duration
	if p, errPerfil := perfil.Carregar(); errPerfil == nil && p != nil {
		if *promptTokens <= 0 {
			*promptTokens = 1000
		}
		if *saidaTokens <= 0 {
			*saidaTokens = 300
		}
		resEst, errEst := estimar.Comparar(p, *promptTokens, *saidaTokens, *rodadas)
		if errEst == nil && resEst != nil {
			if modoEscolhido == "LOCAL" {
				tempoEstimado = resEst.TempoLocal
			} else {
				tempoEstimado = resEst.TempoGroq
			}
		}
	}

	reg := &perfil.RegistroTarefa{
		Data:          time.Now().Format("2006-01-02 15:04:05"),
		Tipo:          tipoEscolhido,
		Modo:          modoEscolhido,
		PromptTokens:  *promptTokens,
		GenTokens:     *saidaTokens,
		Rodadas:       *rodadas,
		TempoEstimado: tempoEstimado,
		TempoReal:     duracaoReal,
	}

	if err := perfil.RegistrarTarefa(reg); err != nil {
		return fmt.Errorf("falha ao salvar registro: %w", err)
	}

	fmt.Println("\nTarefa registrada com sucesso em config/historico.jsonl!")
	fmt.Printf("Tipo: %s | Modo: %s | Tempo Real: %s\n", reg.Tipo, reg.Modo, estimar.Formatar(reg.TempoReal))
	if reg.TempoEstimado > 0 {
		fmt.Printf("Tempo Estimado: %s | Desvio: %+.1fs (%+.1f%%)\n",
			estimar.Formatar(reg.TempoEstimado), reg.DesvioSegundos, reg.DesvioPct)
	}

	// Mostra se o tipo já possui dados suficientes para ajuste automático
	if ajuste, _ := perfil.ObterAjusteHistorico(reg.Tipo); ajuste != nil {
		if ajuste.TotalRegistros >= 3 {
			fmt.Printf("-> Total de registros para %q: %d (Ajuste automático ativado nas próximas estimativas!)\n", ajuste.Tipo, ajuste.TotalRegistros)
		} else {
			fmt.Printf("-> Total de registros para %q: %d (registre %d mais para ativar ajuste automático)\n", ajuste.Tipo, ajuste.TotalRegistros, 3-ajuste.TotalRegistros)
		}
	}

	return nil
}

func executarRotear(args []string, debugGlobal bool) error {
	fs := flag.NewFlagSet("rotear", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	politica := fs.String("politica", router.PoliticaHeuristica, "Política de roteamento: local, nuvem, heuristico ou icl")
	tarefa := fs.String("tarefa", "", "Descrição/prompt da tarefa agêntica a rotear")
	tokens := fs.Int("tokens", 500, "Estimativa de tokens de contexto da tarefa")
	urlRoteador := fs.String("url-roteador", "", "URL opcional do servidor para política ICL")
	_ = fs.Bool("debug", debugGlobal, "Ativa depuração")

	if err := fs.Parse(args); err != nil {
		return err
	}

	textoTarefa := strings.TrimSpace(*tarefa)
	if textoTarefa == "" && fs.NArg() > 0 {
		textoTarefa = strings.Join(fs.Args(), " ")
	}
	if textoTarefa == "" {
		textoTarefa = "Tarefa padrão de avaliação de roteamento"
	}

	ctx := context.Background()

	// Se a política for ICL e apontar para o llama-server local padrão, garante que esteja rodando
	polNorm := strings.ToLower(strings.TrimSpace(*politica))
	if (polNorm == router.PoliticaICL || polNorm == "4") && *urlRoteador == "" {
		gerenciador, err := iniciar.IniciarLlamaServerSeNecessario(ctx, nil)
		if err == nil && gerenciador != nil {
			defer gerenciador.Encerrar()
		}
	}

	heuristicoFallback := router.NovoRoteadorHeuristico(router.OpcoesHeuristicas{})
	r, err := router.NovoRouter(*politica, router.ConfigRouter{
		ICL: router.OpcoesICL{
			URLRoteador:    *urlRoteador,
			FallbackRouter: heuristicoFallback,
		},
	})
	if err != nil {
		return err
	}

	decisao, err := r.Decidir(ctx, textoTarefa, *tokens)
	if err != nil {
		return err
	}

	fmt.Println("=== DECISÃO DE ROTEAMENTO ===")
	fmt.Printf("Política:     %s\n", strings.ToUpper(polNorm))
	fmt.Printf("Destino:      %s\n", strings.ToUpper(decisao.Destino))
	fmt.Printf("Confiança:    %.2f\n", decisao.Confianca)
	fmt.Printf("Latência:     %d ms\n", decisao.LatenciaMS)
	fmt.Printf("Tokens gasto: %d\n", decisao.TokensGasto)
	fmt.Printf("Motivo:       %s\n", decisao.Motivo)

	return nil
}

func executarProxy(args []string, debugGlobal bool) error {
	fs := flag.NewFlagSet("proxy", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	endereco := fs.String("endereco", proxy.EnderecoPadraoProxy, "Endereço local de escuta (ex: 127.0.0.1:8088)")
	condicao := fs.String("condicao", "3", "Condição experimental: 1 (Local), 2 (Nuvem), 3 (Regras), 4 (ICL)")
	urlLocal := fs.String("url-local", proxy.URLLocalChatPadrao, "URL de chat/completions do llama-server")
	urlNuvem := fs.String("url-nuvem", proxy.URLGroqChatPadrao, "URL de chat/completions da nuvem (Groq)")
	_ = fs.Bool("debug", debugGlobal, "Ativa depuração")

	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Se a condição puder usar o llama-server local (1, 3 ou 4), garante que esteja ativo
	condID, _, err := proxy.NormalizarCondicao(*condicao)
	if err != nil {
		return err
	}
	if condID != "2" {
		if _, errL := iniciar.IniciarLlamaServerSeNecessario(ctx, nil); errL != nil {
			fmt.Fprintf(os.Stderr, "[PROXY] Aviso ao iniciar llama-server: %v\n", errL)
		}
	}

	srv, err := proxy.NovoServidorProxy(proxy.ConfigProxy{
		Endereco: *endereco,
		Condicao: condID,
		URLLocal: *urlLocal,
		URLNuvem: *urlNuvem,
	})
	if err != nil {
		return err
	}

	return srv.Iniciar(ctx)
}

func executarBenchmark(args []string, debugGlobal bool) error {
	fs := flag.NewFlagSet("benchmark", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	dataset := fs.String("dataset", "", "Caminho para o arquivo JSON de tarefas (padrão: config/dataset_benchmark.json)")
	condicao := fs.String("condicao", "all", "Condição experimental: 1, 2, 3, 4 ou all")
	saida := fs.String("saida", filepath.Join(perfil.Raiz(), "config", "resultados_benchmark.jsonl"), "Arquivo .jsonl de saída dos resultados")
	urlLocal := fs.String("url-local", "http://127.0.0.1:8080/completion", "Endpoint do llama-server local")
	urlNuvem := fs.String("url-nuvem", "https://api.groq.com/openai/v1/chat/completions", "Endpoint da nuvem Groq")
	_ = fs.Bool("debug", debugGlobal, "Ativa depuração")

	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx := context.Background()

	// Garante llama-server ativo se o benchmark incluir condições locais/híbridas e apontar para localhost
	if strings.Contains(*urlLocal, "127.0.0.1") || strings.Contains(*urlLocal, "localhost") {
		gerenciador, errL := iniciar.IniciarLlamaServerSeNecessario(ctx, nil)
		if errL == nil && gerenciador != nil {
			defer gerenciador.Encerrar()
		}
	}

	resultados, err := benchmark.ExecutarBenchmark(ctx, benchmark.OpcoesBenchmark{
		CaminhoDataset: *dataset,
		Condicao:       *condicao,
		CaminhoSaida:   *saida,
		URLLocal:       *urlLocal,
		URLNuvem:       *urlNuvem,
	})
	if err != nil {
		return err
	}

	fmt.Printf("\nBenchmark concluído (%d execuções)! Resultados gravados em: %s\n", len(resultados), *saida)
	return nil
}
