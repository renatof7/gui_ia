package perfil

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErroRegistroInvalido indica dados inconsistentes ao registrar uma tarefa.
var ErroRegistroInvalido = errors.New("dados de registro de tarefa inválidos")

// RegistroTarefa representa uma execução real realizada pelo usuário.
type RegistroTarefa struct {
	Data           string        `json:"data"`
	Tipo           string        `json:"tipo"` // Ex: 'refatoracao', 'testes', 'bugfix', 'novo_recurso'
	Modo           string        `json:"modo"` // 'LOCAL' ou 'GROQ'
	PromptTokens   int           `json:"prompt_tokens"`
	GenTokens      int           `json:"gen_tokens"`
	Rodadas        int           `json:"rodadas"`
	TempoEstimado  time.Duration `json:"tempo_estimado"`  // Nanosegundos serializados pelo Go
	TempoReal      time.Duration `json:"tempo_real"`      // Duração real informada pelo usuário
	DesvioSegundos float64       `json:"desvio_segundos"` // TempoReal - TempoEstimado (em segundos)
	DesvioPct      float64       `json:"desvio_pct"`      // ((TempoReal - TempoEstimado) / TempoEstimado) * 100
}

// CaminhoHistorico retorna o caminho de config/historico.jsonl.
func CaminhoHistorico() string {
	return filepath.Join(Raiz(), "config", "historico.jsonl")
}

// RegistrarTarefa adiciona uma linha JSON ao arquivo historico.jsonl.
// Usa gravação atômica via arquivo temporário + cópia/rename para preservar integridade.
func RegistrarTarefa(reg *RegistroTarefa) error {
	if reg == nil {
		return errors.New("registro não pode ser nulo")
	}
	if reg.Tipo == "" || reg.Modo == "" {
		return fmt.Errorf("%w: tipo e modo são obrigatórios", ErroRegistroInvalido)
	}
	if reg.TempoReal <= 0 {
		return fmt.Errorf("%w: tempo real deve ser maior que zero", ErroRegistroInvalido)
	}

	if reg.Data == "" {
		reg.Data = time.Now().Format("2006-01-02 15:04:05")
	}
	reg.Modo = strings.ToUpper(strings.TrimSpace(reg.Modo))
	reg.Tipo = strings.ToLower(strings.TrimSpace(reg.Tipo))

	if reg.TempoEstimado > 0 {
		diff := reg.TempoReal - reg.TempoEstimado
		reg.DesvioSegundos = diff.Seconds()
		reg.DesvioPct = (float64(diff) / float64(reg.TempoEstimado)) * 100.0
	}

	caminho := CaminhoHistorico()
	dir := filepath.Dir(caminho)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("falha ao criar pasta para histórico: %w", err)
	}

	linhaJSON, err := json.Marshal(reg)
	if err != nil {
		return fmt.Errorf("falha ao serializar registro em JSON: %w", err)
	}
	linhaJSON = append(linhaJSON, '\n')

	// Lê histórico existente se houver
	conteudoExistente, err := os.ReadFile(caminho)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("falha ao ler histórico existente: %w", err)
	}

	// Grava atomicamente com arquivo temporário
	tmpFile, err := os.CreateTemp(dir, "historico-*.tmp")
	if err != nil {
		return fmt.Errorf("falha ao criar arquivo temporário de histórico: %w", err)
	}
	tmpName := tmpFile.Name()

	sucesso := false
	defer func() {
		if !sucesso {
			_ = os.Remove(tmpName)
		}
	}()

	if len(conteudoExistente) > 0 {
		if _, err := tmpFile.Write(conteudoExistente); err != nil {
			_ = tmpFile.Close()
			return fmt.Errorf("falha ao escrever registros anteriores: %w", err)
		}
	}

	if _, err := tmpFile.Write(linhaJSON); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao escrever novo registro: %w", err)
	}

	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao sincronizar histórico: %w", err)
	}

	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("falha ao fechar temporário de histórico: %w", err)
	}

	if err := os.Rename(tmpName, caminho); err != nil {
		return fmt.Errorf("falha ao renomear arquivo temporário para %s: %w", caminho, err)
	}

	sucesso = true
	return nil
}

// CarregarHistorico lê todas as linhas de historico.jsonl.
func CarregarHistorico() ([]RegistroTarefa, error) {
	caminho := CaminhoHistorico()

	f, err := os.Open(caminho)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil // Histórico ainda não iniciado
		}
		return nil, fmt.Errorf("erro ao abrir histórico: %w", err)
	}
	defer f.Close()

	var registros []RegistroTarefa
	scanner := bufio.NewScanner(f)
	linhaNum := 0
	for scanner.Scan() {
		linhaNum++
		texto := strings.TrimSpace(scanner.Text())
		if texto == "" {
			continue
		}
		var reg RegistroTarefa
		if err := json.Unmarshal([]byte(texto), &reg); err != nil {
			return nil, fmt.Errorf("linha %d de historico.jsonl inválida: %w", linhaNum, err)
		}
		registros = append(registros, reg)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("erro ao ler linhas do histórico: %w", err)
	}

	return registros, nil
}

// AjusteTipo calcula médias de saída e rodadas para um tipo de tarefa específico.
type AjusteTipo struct {
	Tipo           string
	TotalRegistros int
	MediaGenTokens int
	MediaRodadas   int
	DesvioMedioPct float64 // Desvio percentual médio entre estimado e real
}

// ObterAjusteHistorico analisa os registros do histórico para o tipo informado.
// Se houver 3 ou mais registros daquele tipo, calcula os parâmetros médios reais.
func ObterAjusteHistorico(tipo string) (*AjusteTipo, error) {
	tipo = strings.ToLower(strings.TrimSpace(tipo))
	if tipo == "" {
		return nil, nil
	}

	registros, err := CarregarHistorico()
	if err != nil {
		return nil, err
	}

	somaSaida := 0
	somaRodadas := 0
	somaDesvioPct := 0.0
	cont := 0

	for _, reg := range registros {
		if reg.Tipo == tipo {
			somaSaida += reg.GenTokens
			somaRodadas += reg.Rodadas
			somaDesvioPct += reg.DesvioPct
			cont++
		}
	}

	if cont == 0 {
		return nil, nil
	}

	ajuste := &AjusteTipo{
		Tipo:           tipo,
		TotalRegistros: cont,
		MediaGenTokens: somaSaida / cont,
		MediaRodadas:   somaRodadas / cont,
		DesvioMedioPct: somaDesvioPct / float64(cont),
	}
	if ajuste.MediaRodadas < 1 {
		ajuste.MediaRodadas = 1
	}

	return ajuste, nil
}
