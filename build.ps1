<#
.SYNOPSIS
    Script de compilação multi-plataforma do ssdai para Windows, Linux e macOS (Darwin).
.DESCRIPTION
    Compila o CLI ssdai utilizando apenas a biblioteca padrão do Go, gerando
    binários portáteis dentro da pasta bin/.
.PARAMETER Target
    Alvo da compilação: 'all' (padrão), 'windows', 'linux' ou 'darwin'.
#>

[CmdletBinding()]
param (
    [ValidateSet('all', 'windows', 'linux', 'darwin')]
    [string]$Target = 'all'
)

$ErrorActionPreference = "Stop"

# Localizar o compilador Go (prioriza a instalação oficial do sistema para evitar bloqueio do Smart App Control)
$systemGo = "C:\Program Files\Go\bin\go.exe"
if (Test-Path $systemGo) {
    $goCmd = $systemGo
} else {
    $goCmd = Get-Command "go" -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Source -ErrorAction SilentlyContinue
}
if (-not $goCmd) {
    $portableGo = Join-Path $PSScriptRoot ".tools\go\bin\go.exe"
    if (Test-Path $portableGo) {
        $goCmd = $portableGo
    } else {
        Write-Error "Compilador Go não encontrado no PATH nem em .tools\go\bin\go.exe."
        exit 1
    }
}

# Configurar caches locais para evitar conflitos de permissão em ambientes móveis
if (-not $env:GOCACHE -and (Test-Path (Join-Path $PSScriptRoot ".tools"))) {
    $env:GOCACHE = Join-Path $PSScriptRoot ".tools\gocache"
    $env:GOTMPDIR = Join-Path $PSScriptRoot ".tools\gotmp"
}

# Garantir existência da pasta de saída
$binDir = Join-Path $PSScriptRoot "bin"
if (-not (Test-Path $binDir)) {
    New-Item -ItemType Directory -Path $binDir -Force | Out-Null
}

Write-Host "=========================================" -ForegroundColor Cyan
Write-Host "  Compilador Go: $goCmd" -ForegroundColor Cyan
Write-Host "  Destino dos binários: $binDir" -ForegroundColor Cyan
Write-Host "=========================================" -ForegroundColor Cyan

function Compilar-Binario {
    param (
        [string]$GoOS,
        [string]$GoArch,
        [string]$OutputName
    )

    $outputPath = Join-Path $binDir $OutputName
    Write-Host "[Compilando] $GoOS/$GoArch -> $OutputName ... " -NoNewline -ForegroundColor Yellow

    $env:GOOS = $GoOS
    $env:GOARCH = $GoArch
    $env:CGO_ENABLED = "0"

    & $goCmd build -trimpath -ldflags="-s -w" -o $outputPath .
    if ($LASTEXITCODE -eq 0) {
        Write-Host "OK" -ForegroundColor Green
    } else {
        Write-Host "FALHOU" -ForegroundColor Red
        throw "Erro compilando para $GoOS/$GoArch"
    }
}

try {
    if ($Target -eq 'all' -or $Target -eq 'windows') {
        Compilar-Binario -GoOS "windows" -GoArch "amd64" -OutputName "ssdai-windows-amd64.exe"
        # Copia padrão para uso local direto (renomeia se estiver em execução no Windows)
        $destExe = Join-Path $binDir "ssdai.exe"
        $oldExe = Join-Path $binDir "ssdai.old.exe"
        if (Test-Path $destExe) {
            Remove-Item $oldExe -Force -ErrorAction SilentlyContinue
            Move-Item $destExe $oldExe -Force -ErrorAction SilentlyContinue
        }
        Copy-Item (Join-Path $binDir "ssdai-windows-amd64.exe") $destExe -Force
        Remove-Item $oldExe -Force -ErrorAction SilentlyContinue
    }

    if ($Target -eq 'all' -or $Target -eq 'linux') {
        Compilar-Binario -GoOS "linux" -GoArch "amd64" -OutputName "ssdai-linux-amd64"
    }

    if ($Target -eq 'all' -or $Target -eq 'darwin') {
        Compilar-Binario -GoOS "darwin" -GoArch "amd64" -OutputName "ssdai-darwin-amd64"
        Compilar-Binario -GoOS "darwin" -GoArch "arm64" -OutputName "ssdai-darwin-arm64"
    }

    Write-Host "`nCompilação concluída com sucesso!" -ForegroundColor Green
}
finally {
    # Restaurar variáveis de ambiente para a sessão atual
    Remove-Item env:GOOS -ErrorAction SilentlyContinue
    Remove-Item env:GOARCH -ErrorAction SilentlyContinue
    Remove-Item env:CGO_ENABLED -ErrorAction SilentlyContinue
}
