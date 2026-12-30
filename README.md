<p align="center">
  <img src="assets/hub.png" alt="Kuribox" width="160" />
</p>

# Kuribox — Beta (`v1.6.0`)

**Kuribox** es un lanzador estilo **Xbox Dashboard** para PC con perfiles en la nube, lista de amigos, invitaciones tipo Steam, respaldo automático de partidas, **Xbox Link / System Link** y actualizaciones ligeras automáticas.

> Esta publicación incluye **únicamente la aplicación cliente** (modo usuario). No incluye juegos, ISOs ni herramientas de administración.

## Descargar y probar

1. Clona este repositorio o descarga el ZIP desde **Code → Download ZIP** (o descarga `Kuribox.exe` y `hub_server.json` juntos en la misma carpeta).
2. Ejecuta **`Kuribox.exe`** (Windows 10/11 x64).
   - *Nota:* Si Windows SmartScreen pregunta por primera vez (al no estar firmado digitalmente aún), pulsa **Más información → Ejecutar de todas formas**.
3. Inicia sesión o crea tu **perfil de Kuribox** en la esquina superior derecha.
4. Instala o ubica tus juegos compatibles desde la pestaña **JUEGOS** y juega en línea desde **Amigos** (`Shift + Tab`) o **XBOX LINK**.

## Qué incluye esta versión (`v1.6.0`)

- Nuevo icono oficial de **Kuribox**.
- Perfiles en la nube con avatar personalizado desde tu PC, lista de amigos e invitaciones directas (incluyendo botón **Unirse** a salas `COG-XXXX` de Gears of War 3).
- Selector de gráficos (`Auto / Lite / Balanceado / Ultra`) y límite de FPS (`Auto / 30 / 60 / 120 FPS`).
- Menú en juego propio de Kuribox (`Back + Start` en mando Xbox o `F1` en teclado) para **Gears of War 3**, con contador de FPS en esquina.
- Descargas en la nube en una carpeta común, barra de progreso en tiempo real y botón **Cancelar**.
- Actualizaciones automáticas incrementales sin crear accesos directos duplicados en el escritorio.

## Requisitos

- Windows 10 o Windows 11 (64 bits).
- [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) (normalmente ya viene instalado en Windows 10/11).
- [Visual C++ 2015–2022 Redistributable (x64)](https://aka.ms/vs/17/release/vc_redist.x64.exe) (requerido para algunos títulos como Hulk).

## Archivos del paquete

- `Kuribox.exe` — Aplicación cliente (modo usuario, `v1.6.0`, compilada con metadatos `VERSIONINFO` y manifiesto `asInvoker`).
  - SHA-256: `DE52A37680077BE7994FD378F9EA0ED462D4F14B63BEBE036E669C94C01FC66F`
- `hub_server.json` — Dirección pública del servidor de catálogo, parches y perfiles.

> *Nota sobre falsos positivos:* Al ser una beta aún sin certificado de firma digital comercial, algunos navegadores (Chrome/Edge) pueden mostrar advertencia al bajar un `.exe` dentro de un `.zip` desde GitHub. Puedes verificar el archivo subiendo `Kuribox.exe` directamente en **VirusTotal → File** y comparando el SHA-256 de arriba.
