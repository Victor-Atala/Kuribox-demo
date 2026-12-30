<p align="center">
  <img src="assets/hub.png" alt="Kuribox" width="160" />
</p>

# Kuribox — Beta (`v1.6.0`)

**Kuribox** es un lanzador estilo **Xbox Dashboard** para PC con perfiles en la nube, lista de amigos, invitaciones tipo Steam, respaldo automático de partidas, **Xbox Link / System Link** y actualizaciones ligeras automáticas.

## Descargar y probar

Ve a [**Releases**](https://github.com/Victor-Atala/Kuribox-demo/releases) y descarga los 2 archivos del último release (compilados automáticamente con **GitHub Actions**):

1. Descarga **`Kuribox.exe`** y **`hub_server.json`** en la misma carpeta (opcionalmente verifica el hash contra **`SHA256SUMS.txt`**).
2. Ejecuta **`Kuribox.exe`** (Windows 10/11 x64).
   - *Nota:* Mientras el binario beta no tenga certificado comercial de firma de código, Windows SmartScreen puede mostrar aviso la primera vez (*Más información → Ejecutar de todas formas*).
3. Inicia sesión o crea tu **perfil de Kuribox** en la esquina superior derecha.

## Transparencia y compilación

- **Sin UPX ni empaquetadores**, y sin `-s -w` (símbolos Go intactos para reducir falsos positivos).
- **Metadatos Windows (`VERSIONINFO`) + manifiesto `asInvoker` + icono multi-resolución** embebidos en `cmd/gamehub/rsrc_windows_amd64.syso` (generable con `tools/make_ico_syso.go`).
- **Compilación reproducible** desde este código fuente mediante [`.github/workflows/release.yml`](.github/workflows/release.yml), que corre `go test ./...`, verifica `VERSIONINFO`, calcula **`SHA256SUMS.txt`** y publica el release en GitHub.

### Compilar localmente

```powershell
go test ./...
go build -ldflags "-H=windowsgui -X main.appMode=user" -o Kuribox.exe ./cmd/gamehub
```

## Verificar hash SHA-256

```powershell
Get-FileHash .\Kuribox.exe -Algorithm SHA256
```

Compara el resultado con `SHA256SUMS.txt` publicado en el release correspondiente.

## Requisitos

- Windows 10 o Windows 11 (64 bits).
- [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) (incluido por defecto en Windows 10/11).
- [Visual C++ 2015–2022 Redistributable (x64)](https://aka.ms/vs/17/release/vc_redist.x64.exe) (requerido para algunos títulos como Hulk).
