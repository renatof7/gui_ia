package perfil

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ErroPerfilCorrompido indica que o arquivo de perfil foi encontrado mas seu conteúdo é inválido.
var ErroPerfilCorrompido = errors.New("arquivo de perfil corrompido")

// PontoCalibracao representa as medições de velocidade para um contexto específico.
type PontoCalibracao struct {
	TamanhoContexto      int     `json:"tamanho_contexto"`
	LocalPromptTokensSec float64 `json:"local_prompt_tokens_sec"`
	LocalGenTokensSec    float64 `json:"local_gen_tokens_sec"`
	GroqPromptTokensSec  float64 `json:"groq_prompt_tokens_sec"`
	GroqGenTokensSec     float64 `json:"groq_gen_tokens_sec"`
}

// Perfil armazena os dados de calibração entre os modos local e Groq.
type Perfil struct {
	DataCalibracao string `json:"data_calibracao"`
	ModeloLocal    string `json:"modelo_local"`
	ModeloGroq     string `json:"modelo_groq"`

	// Campos de ponto único (compatibilidade com versão inicial e Fase 2)
	LocalPromptTokensSec float64 `json:"local_prompt_tokens_sec,omitempty"`
	LocalGenTokensSec    float64 `json:"local_gen_tokens_sec,omitempty"`
	GroqPromptTokensSec  float64 `json:"groq_prompt_tokens_sec,omitempty"`
	GroqGenTokensSec     float64 `json:"groq_gen_tokens_sec,omitempty"`

	// Pontos para interpolação por tamanho de contexto
	Pontos []PontoCalibracao `json:"pontos,omitempty"`
}

// Raiz determina a pasta raiz do SSD portátil.
// Prioriza a variável SSDAI_RAIZ (essencial para testes e portabilidade);
// se não estiver definida, usa o diretório onde o executável reside.
// Caso o executável esteja na pasta 'bin' (ex: bin/ssdai.exe), a raiz do SSD é a pasta pai.
func Raiz() string {
	if r := os.Getenv("SSDAI_RAIZ"); r != "" {
		return filepath.Clean(r)
	}
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	dir := filepath.Clean(filepath.Dir(exe))
	if strings.EqualFold(filepath.Base(dir), "bin") {
		return filepath.Dir(dir)
	}
	return dir
}

// CaminhoPerfil retorna o caminho absoluto/relativo do arquivo perfil.json dentro de config.
func CaminhoPerfil() string {
	return filepath.Join(Raiz(), "config", "perfil.json")
}

// Salvar grava o perfil de forma atômica utilizando arquivo temporário + rename,
// evitando corrupção de dados caso o processo seja interrompido durante a escrita.
func Salvar(p *Perfil) error {
	if p == nil {
		return errors.New("perfil não pode ser nulo")
	}

	caminho := CaminhoPerfil()
	dir := filepath.Dir(caminho)

	// Garante que o diretório de configuração existe
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("falha ao criar pasta de configuração %s: %w", dir, err)
	}

	// Cria o arquivo temporário no mesmo diretório para garantir que o rename seja atômico no mesmo volume
	tmpFile, err := os.CreateTemp(dir, "perfil-*.tmp")
	if err != nil {
		return fmt.Errorf("falha ao criar arquivo temporário em %s: %w", dir, err)
	}
	tmpName := tmpFile.Name()

	// Assegura limpeza do temporário em caso de erro prematuro
	sucesso := false
	defer func() {
		if !sucesso {
			_ = os.Remove(tmpName)
		}
	}()

	dados, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao serializar perfil em JSON: %w", err)
	}

	if _, err := tmpFile.Write(dados); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao escrever no arquivo temporário: %w", err)
	}

	// Força descarga dos buffers para o disco antes do rename
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("falha ao sincronizar dados em disco: %w", err)
	}

	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("falha ao fechar arquivo temporário: %w", err)
	}

	// Substituição atômica pelo arquivo final
	if err := os.Rename(tmpName, caminho); err != nil {
		return fmt.Errorf("falha ao renomear arquivo temporário para %s: %w", caminho, err)
	}

	sucesso = true
	return nil
}

// Carregar lê o arquivo perfil.json e valida sua consistência.
// Retorna mensagens informativas se o arquivo não existir ou estiver corrompido.
func Carregar() (*Perfil, error) {
	caminho := CaminhoPerfil()

	dados, err := os.ReadFile(caminho)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("perfil não encontrado em %s: execute 'ssdai calibrar' primeiro: %w", caminho, err)
		}
		return nil, fmt.Errorf("erro ao ler perfil em %s: %w", caminho, err)
	}

	// Se o arquivo estiver vazio, é considerado corrompido
	if len(dados) == 0 {
		return nil, fmt.Errorf("%w: arquivo %s está vazio. Execute 'ssdai calibrar' para gerar um novo perfil", ErroPerfilCorrompido, caminho)
	}

	var p Perfil
	if err := json.Unmarshal(dados, &p); err != nil {
		return nil, fmt.Errorf("%w: JSON inválido em %s (%v). Execute 'ssdai calibrar' para gerar um novo perfil", ErroPerfilCorrompido, caminho, err)
	}

	// Validação mínima de sanidade dos dados
	if p.LocalGenTokensSec <= 0 && len(p.Pontos) == 0 {
		return nil, fmt.Errorf("%w: dados de calibração ausentes ou inválidos em %s. Execute 'ssdai calibrar' para calibrar novamente", ErroPerfilCorrompido, caminho)
	}

	return &p, nil
}

// NovoPerfil cria uma instância inicializada com a data atual formatada.
func NovoPerfil(modeloLocal, modeloGroq string) *Perfil {
	return &Perfil{
		DataCalibracao: time.Now().Format("2006-01-02 15:04:05"),
		ModeloLocal:    modeloLocal,
		ModeloGroq:     modeloGroq,
	}
}

// ObterPontos retorna a lista de pontos de calibração ordenados por tamanho crescente.
// Se o perfil for de versão antiga (com métricas únicas sem a lista de pontos),
// sintetiza um ponto padrão para manter compatibilidade total com perfil.json antigo.
func (p *Perfil) ObterPontos() []PontoCalibracao {
	if len(p.Pontos) > 0 {
		pontos := make([]PontoCalibracao, len(p.Pontos))
		copy(pontos, p.Pontos)
		sort.Slice(pontos, func(i, j int) bool {
			return pontos[i].TamanhoContexto < pontos[j].TamanhoContexto
		})
		return pontos
	}

	return []PontoCalibracao{
		{
			TamanhoContexto:      1000,
			LocalPromptTokensSec: p.LocalPromptTokensSec,
			LocalGenTokensSec:    p.LocalGenTokensSec,
			GroqPromptTokensSec:  p.GroqPromptTokensSec,
			GroqGenTokensSec:     p.GroqGenTokensSec,
		},
	}
}

// Interpolar calcula as taxas de tokens/s estimadas para um dado tamanho de contexto.
// Em CPU, a velocidade cai significativamente com o aumento do contexto (devido à banda
// de memória e processamento de atenção). A interpolação linear entre os pontos mais
// próximos reflete esse comportamento com muito mais fidelidade do que uma métrica fixa.
func (p *Perfil) Interpolar(tamanho int) PontoCalibracao {
	pontos := p.ObterPontos()
	if len(pontos) == 0 {
		return PontoCalibracao{TamanhoContexto: tamanho}
	}

	// Caso com ponto único (perfil legado ou medição única)
	if len(pontos) == 1 {
		res := pontos[0]
		res.TamanhoContexto = tamanho
		return res
	}

	// Se o contexto solicitado for menor ou igual ao primeiro ponto medido
	if tamanho <= pontos[0].TamanhoContexto {
		res := pontos[0]
		res.TamanhoContexto = tamanho
		return res
	}

	// Se o contexto solicitado for maior ou igual ao último ponto medido
	ultimo := len(pontos) - 1
	if tamanho >= pontos[ultimo].TamanhoContexto {
		res := pontos[ultimo]
		res.TamanhoContexto = tamanho
		return res
	}

	// Interpolação linear entre o par de pontos [p0, p1]
	for i := 0; i < ultimo; i++ {
		p0 := pontos[i]
		p1 := pontos[i+1]
		if tamanho >= p0.TamanhoContexto && tamanho <= p1.TamanhoContexto {
			deltaX := float64(p1.TamanhoContexto - p0.TamanhoContexto)
			if deltaX <= 0 {
				res := p0
				res.TamanhoContexto = tamanho
				return res
			}
			t := float64(tamanho-p0.TamanhoContexto) / deltaX

			interp := func(v0, v1 float64) float64 {
				return v0 + t*(v1-v0)
			}

			return PontoCalibracao{
				TamanhoContexto:      tamanho,
				LocalPromptTokensSec: interp(p0.LocalPromptTokensSec, p1.LocalPromptTokensSec),
				LocalGenTokensSec:    interp(p0.LocalGenTokensSec, p1.LocalGenTokensSec),
				GroqPromptTokensSec:  interp(p0.GroqPromptTokensSec, p1.GroqPromptTokensSec),
				GroqGenTokensSec:     interp(p0.GroqGenTokensSec, p1.GroqGenTokensSec),
			}
		}
	}

	res := pontos[ultimo]
	res.TamanhoContexto = tamanho
	return res
}
