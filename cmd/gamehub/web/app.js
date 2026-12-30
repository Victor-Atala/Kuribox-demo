(() => {
  const $ = (id) => document.getElementById(id);

  if (window.location.protocol === "file:") {
    $("fileProtoAlert").classList.remove("hidden");
    return;
  }

  const GAMES_META = [
    {
      id: "pgr2",
      title: "Project Gotham Racing 2",
      eyebrow: "XBOX CLASSIC • CONDUCCIÓN",
      icon: "assets/pgr2.ico",
      userSubtitle: "Incluye modo Interconexión / Xbox Link y personalización de placas.",
      adminSubtitle: "Ejecuta game\\PGR2.exe directamente con soporte de mando SDL (sin abrir Edge)."
    },
    {
      id: "hulk",
      title: "Hulk: Ultimate Destruction",
      eyebrow: "XBOX CLASSIC • ACCIÓN MUNDO ABIERTO",
      icon: "assets/hulk.ico",
      userSubtitle: "Aventura clásica de destrucción total lista para jugar en PC.",
      adminSubtitle: "Ejecuta Hulk: Ultimate Destruction directo desde el disco."
    },
    {
      id: "skylanders",
      title: "Skylanders: Giants",
      eyebrow: "EDICIÓN CONSOLA • PORTAL F6 / USB",
      icon: "assets/skylanders.ico",
      userSubtitle: "Ajuste automático de gráficos y voces en Español Latinoamericano.",
      adminSubtitle: "Auto-detecta GPU (Normal / Lite fluido) y entra en Español Latinoamericano."
    },
    {
      id: "gears3",
      title: "Gears of War 3",
      eyebrow: "XBOX 360 • NATIVO DX12",
      icon: "assets/gears3.ico",
      userSubtitle: "Port nativo en DirectX 12 con DLCs (4D5308AB) y soporte de mando XInput.",
      adminSubtitle: "Ejecuta Gears3Native.exe directo sin consola en pantalla completa sin bordes (iGPU/dGPU)."
    }
  ];

  const GAME_IDS = GAMES_META.map((g) => g.id);

  const state = {
    appMode: "user",
    hub: null,
    catalog: null,
    catalogErr: "",
    selectedGameId: "pgr2",
    selectedAutoPicked: false,
    optionsExpandedById: {},
    launchingIds: {},
    pollTimer: null,
    roomBeatTimer: null,
    platesInstalled: false,
    plates: [],
    plateProfiles: [],
    selectedProfileId: "",
    plateTextDirty: false,
    selectedPlateId: "hongkong",
    plateImgObj: null,
    plateDataUrl: "",
    plateRev: 0,
    soundEnabled: localStorage.getItem("gamehub_xbox_sfx") !== "off",
    audioCtx: null,
    introActive: false,
    introHideTimer: null,
    updateModalDismissedKey: "",
    pendingPopupAfterIntro: false,
    welcomeShown: false,
    initialCatalogSettled: false
  };

  function isAdminMode() {
    return state.appMode === "admin";
  }

  function getMeta(id) {
    return GAMES_META.find((g) => g.id === id) || GAMES_META[0];
  }

  function formatBytes(bytes) {
    if (!bytes || bytes <= 0) return "0 MB";
    const gb = bytes / (1024 * 1024 * 1024);
    if (gb >= 1) return `${gb.toFixed(2)} GB`;
    const mb = bytes / (1024 * 1024);
    if (mb >= 1) return `${mb.toFixed(1)} MB`;
    return `${(bytes / 1024).toFixed(1)} KB`;
  }

  function updateSoundButton() {
    $("btnToggleSound").textContent = state.soundEnabled ? "🔊 SFX" : "🔇 SFX";
  }

  function playXboxSfx(kind) {
    if (!state.soundEnabled || state.introActive) return;
    try {
      const AC = window.AudioContext || window.webkitAudioContext;
      if (!AC) return;
      if (!state.audioCtx) state.audioCtx = new AC();
      const ctx = state.audioCtx;
      if (ctx.state === "suspended") ctx.resume().catch(() => {});

      const now = ctx.currentTime;
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.connect(gain);
      gain.connect(ctx.destination);

      if (kind === "confirm") {
        osc.type = "triangle";
        osc.frequency.setValueAtTime(520, now);
        osc.frequency.exponentialRampToValueAtTime(860, now + 0.08);
        gain.gain.setValueAtTime(0.055, now);
        gain.gain.exponentialRampToValueAtTime(0.001, now + 0.12);
        osc.start(now);
        osc.stop(now + 0.13);
      } else if (kind === "tab") {
        osc.type = "sine";
        osc.frequency.setValueAtTime(340, now);
        osc.frequency.exponentialRampToValueAtTime(560, now + 0.07);
        gain.gain.setValueAtTime(0.045, now);
        gain.gain.exponentialRampToValueAtTime(0.001, now + 0.09);
        osc.start(now);
        osc.stop(now + 0.1);
      } else {
        osc.type = "sine";
        osc.frequency.setValueAtTime(640, now);
        osc.frequency.exponentialRampToValueAtTime(420, now + 0.045);
        gain.gain.setValueAtTime(0.035, now);
        gain.gain.exponentialRampToValueAtTime(0.001, now + 0.06);
        osc.start(now);
        osc.stop(now + 0.065);
      }
    } catch (_) {
      // Ignore WebAudio restrictions cleanly
    }
  }

  // Classic Original Xbox Startup Intro
  function dismissXboxIntro() {
    const overlay = $("xboxBootOverlay");
    const vid = $("xboxIntroVideo");
    if (!overlay || !state.introActive) return;
    state.introActive = false;
    overlay.classList.add("fading");
    if (state.introHideTimer) clearTimeout(state.introHideTimer);
    state.introHideTimer = setTimeout(() => {
      state.introHideTimer = null;
      overlay.classList.add("hidden");
      try {
        vid.pause();
      } catch (_) {}
      if (state.pendingPopupAfterIntro) {
        state.pendingPopupAfterIntro = false;
        maybeShowUpdateModal(true);
      } else {
        maybeShowStartupGreeting();
      }
    }, 460);
  }

  function startXboxIntro(fromReplay = false) {
    const overlay = $("xboxBootOverlay");
    const vid = $("xboxIntroVideo");
    const unmuteBtn = $("btnBootUnmute");
    if (!overlay || !vid) return;

    if (state.introHideTimer) {
      clearTimeout(state.introHideTimer);
      state.introHideTimer = null;
    }

    if (!fromReplay && new URLSearchParams(window.location.search).get("nointro") === "1") {
      overlay.classList.add("hidden");
      state.introActive = false;
      if (state.pendingPopupAfterIntro) {
        state.pendingPopupAfterIntro = false;
        maybeShowUpdateModal(true);
      } else {
        maybeShowStartupGreeting();
      }
      return;
    }

    state.introActive = true;
    overlay.classList.remove("hidden", "fading");
    unmuteBtn.classList.add("hidden");
    vid.currentTime = 0;
    vid.muted = false;

    const failTimer = setTimeout(() => {
      if (state.introActive && vid.readyState === 0) {
        dismissXboxIntro();
      }
    }, 2200);

    vid.onplaying = () => clearTimeout(failTimer);
    vid.onended = () => dismissXboxIntro();
    vid.onerror = () => {
      clearTimeout(failTimer);
      dismissXboxIntro();
    };

    vid.play().catch(() => {
      vid.muted = true;
      unmuteBtn.classList.remove("hidden");
      vid.play().catch(() => {
        clearTimeout(failTimer);
        dismissXboxIntro();
      });
    });
  }

  $("btnBootSkip").addEventListener("click", dismissXboxIntro);
  $("btnBootUnmute").addEventListener("click", () => {
    const vid = $("xboxIntroVideo");
    vid.muted = false;
    $("btnBootUnmute").classList.add("hidden");
  });
  $("btnReplayIntro").addEventListener("click", () => {
    playXboxSfx("confirm");
    startXboxIntro(true);
  });
  $("btnToggleSound").addEventListener("click", () => {
    state.soundEnabled = !state.soundEnabled;
    localStorage.setItem("gamehub_xbox_sfx", state.soundEnabled ? "on" : "off");
    updateSoundButton();
    if (state.soundEnabled) playXboxSfx("nav");
  });

  async function api(url, method = "GET", body = null) {
    const opts = { method, headers: {} };
    if (body !== null) {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body);
    }
    const res = await fetch(url, opts);
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || `Error HTTP ${res.status}`);
    return data;
  }

  function setBusy(busy) {
    document.querySelectorAll("button").forEach((b) => {
      if (b.id !== "btnQuit" && b.id !== "btnBootSkip" && b.id !== "btnBootUnmute" && b.id !== "btnToggleSound") {
        b.disabled = busy;
      }
    });
  }

  function applyModeVisibility() {
    const admin = isAdminMode();
    document.body.dataset.mode = state.appMode;
    document.querySelectorAll(".admin-only").forEach((el) => {
      el.classList.toggle("hidden", !admin);
    });
    if (!admin && !$("tab-creator").classList.contains("hidden")) {
      switchTab("library");
    }
    $("modeBadge").textContent = admin ? "MODO ADMIN" : "MODO JUGADOR";
    $("brandSubtitle").textContent = admin
      ? "Centro de administración y publicación de parches"
      : "Consola Xbox Classic • Actualizaciones automáticas";

    if (admin) {
      $("plateHeaderTag").textContent = "Personalizador DXT5 • XPR0";
      $("plateTextColorLabel").textContent = "Color del texto en el juego (Cities.Ini)";
      $("plateBackupNote").textContent = "Copia original protegida en PCApp\\placa_original\\. Cierra PGR2 antes de reemplazar.";
      $("onlineJoinDesc").textContent = "Al unirte se actualiza join_ip en game\\pgr2.toml y se lanza PGR2 directo.";
    } else {
      $("plateHeaderTag").textContent = "Personalizador de Matrículas";
      $("plateTextColorLabel").textContent = "Color del texto en la placa";
      $("plateBackupNote").textContent = "Copia original guardada de forma segura. Cierra PGR2 antes de reemplazar.";
      $("onlineJoinDesc").textContent = "Al unirte, PGR2 se configurará automáticamente y se abrirá directo en tu pantalla.";
    }
  }

  function switchTab(target) {
    document.querySelectorAll(".tab").forEach((b) => b.classList.toggle("active", b.dataset.tab === target));
    $("tab-library").classList.toggle("hidden", target !== "library");
    $("tab-plates").classList.toggle("hidden", target !== "plates");
    $("tab-online").classList.toggle("hidden", target !== "online");
    if (isAdminMode()) {
      $("tab-creator").classList.toggle("hidden", target !== "creator");
    } else {
      $("tab-creator").classList.add("hidden");
    }
    if (target === "plates") loadPlates().catch(() => {});
    if (target === "online") {
      loadRooms().catch(() => {});
      if (window.GameHubSocial && typeof window.GameHubSocial.openFriendsOverlay === "function") {
        window.GameHubSocial.openFriendsOverlay();
      }
    }
  }

  document.querySelectorAll(".tab").forEach((btn) => {
    btn.addEventListener("click", () => {
      playXboxSfx("tab");
      switchTab(btn.dataset.tab);
    });
  });

  $("btnToggleServerBar").addEventListener("click", () => {
    if (!isAdminMode()) return;
    $("oracleDrawer").classList.toggle("hidden");
  });

  async function launchGame(id) {
    const meta = getMeta(id);
    if (state.launchingIds[id]) return;
    playXboxSfx("confirm");
    state.launchingIds[id] = true;
    renderLibrary();
    $("progressPhase").textContent = "Iniciando";
    $("progressDetail").textContent = `Abriendo ${meta.title}...`;
    $("progressMessage").textContent = "";
    try {
      await api("/api/hub/launch", "POST", { gameId: id });
      $("progressPhase").textContent = "En ejecución";
      $("progressDetail").textContent = `${meta.title} abierto correctamente.`;
    } catch (err) {
      $("progressPhase").textContent = "Error al abrir";
      $("progressDetail").textContent = err.message;
      alert(err.message);
    } finally {
      setTimeout(() => {
        delete state.launchingIds[id];
        renderLibrary();
      }, 1500);
    }
  }

  function selectGame(id, silent = false) {
    if (state.selectedGameId !== id && !silent) playXboxSfx("nav");
    state.selectedGameId = id;
    renderLibrary();
  }

  function makeBadge(text, cls) {
    const span = document.createElement("span");
    span.className = `badge ${cls}`;
    span.textContent = text;
    return span;
  }

  function hasPendingUpdate(g, remote) {
    if (!g || !g.installed || !remote || !remote.latest || !remote.latest.version) return false;
    return g.installedVersion !== remote.latest.version;
  }

  function filteredMetaList() {
    const q = ($("gameFilterInput").value || "").trim().toLowerCase();
    if (!q) return GAMES_META;
    return GAMES_META.filter((m) => m.title.toLowerCase().includes(q) || m.id.toLowerCase().includes(q));
  }

  function renderBladeStack(list) {
    const box = $("steamSidebarList");
    box.innerHTML = "";
    const games = (state.hub && state.hub.games) || {};
    const installedCount = GAME_IDS.filter((id) => games[id] && games[id].installed).length;
    $("libraryCountBadge").textContent = `${installedCount}/${GAME_IDS.length}`;

    if (list.length === 0) {
      const empty = document.createElement("div");
      empty.className = "meta-box muted-small";
      empty.textContent = "No hay títulos que coincidan con tu búsqueda.";
      box.appendChild(empty);
      return;
    }

    list.forEach((meta) => {
      const g = games[meta.id] || { installed: false };
      const remote = state.catalog && state.catalog[meta.id];
      const updPending = hasPendingUpdate(g, remote);
      const isLaunching = Boolean(state.launchingIds[meta.id]);

      const row = document.createElement("div");
      row.className = `xbox-blade-row${meta.id === state.selectedGameId ? " active" : ""}${g.installed ? "" : " not-installed"}`;

      const selectBtn = document.createElement("button");
      selectBtn.type = "button";
      selectBtn.className = "blade-select-btn";
      selectBtn.addEventListener("click", () => selectGame(meta.id));
      selectBtn.addEventListener("dblclick", () => {
        if (g.installed) launchGame(meta.id);
      });

      const img = document.createElement("img");
      img.className = "blade-icon";
      img.src = meta.icon;
      img.alt = meta.title;

      const copy = document.createElement("div");
      copy.className = "blade-copy";
      const title = document.createElement("span");
      title.className = "blade-title";
      title.textContent = meta.title;
      const sub = document.createElement("span");
      sub.className = "blade-sub";
      sub.textContent = isAdminMode() ? meta.adminSubtitle : meta.userSubtitle;
      copy.append(title, sub);
      selectBtn.append(img, copy);

      const right = document.createElement("div");
      right.className = "blade-right";

      const pill = document.createElement("span");
      if (!g.installed) {
        pill.className = "blade-status-pill missing";
        if (remote && remote.base) {
          pill.textContent = "Listo p/ instalar";
        } else if (state.catalogErr) {
          pill.textContent = "Sin conexión";
        } else {
          pill.textContent = "No detectado";
        }
      } else if (updPending) {
        pill.className = "blade-status-pill update";
        pill.textContent = `Actualización v${remote.latest.version}`;
      } else {
        pill.className = "blade-status-pill";
        pill.textContent = g.installedVersion ? `Listo • v${g.installedVersion}` : "Listo";
      }
      right.appendChild(pill);

      if (g.installed) {
        const playBtn = document.createElement("button");
        playBtn.type = "button";
        playBtn.className = "blade-play-chip";
        playBtn.disabled = isLaunching;
        playBtn.title = `Jugar ${meta.title}`;
        playBtn.textContent = isLaunching ? "..." : "▶ Jugar";
        playBtn.addEventListener("click", (e) => {
          e.stopPropagation();
          launchGame(meta.id);
        });
        right.appendChild(playBtn);
      }

      row.append(selectBtn, right);
      box.appendChild(row);
    });
  }

  function renderPedestalAndActions() {
    const meta = getMeta(state.selectedGameId);
    const games = (state.hub && state.hub.games) || {};
    const g = games[meta.id] || { installed: false, installDir: "" };
    const remote = state.catalog && state.catalog[meta.id];
    const isLaunching = Boolean(state.launchingIds[meta.id]);
    const updPending = hasPendingUpdate(g, remote);

    $("heroIcon").src = meta.icon;
    $("heroIcon").alt = meta.title;
    $("heroEyebrow").textContent = meta.eyebrow;
    $("heroTitle").textContent = meta.title;
    $("heroSubtitle").textContent = isAdminMode() ? meta.adminSubtitle : meta.userSubtitle;

    const badgesBox = $("heroBadges");
    badgesBox.innerHTML = "";
    if (g.installed) {
      badgesBox.appendChild(makeBadge(g.installedVersion ? `Versión v${g.installedVersion}` : "Instalado", "badge-ok"));
      if (updPending) {
        badgesBox.appendChild(makeBadge(`Nueva v${remote.latest.version}`, "badge-warn"));
      } else if (remote && remote.latest) {
        badgesBox.appendChild(makeBadge("Al día", "badge-ok"));
      }
    } else {
      badgesBox.appendChild(makeBadge("No detectado en esta PC", "badge-warn"));
    }
    badgesBox.appendChild(makeBadge(g.hasSaves ? "Partidas guardadas" : "Sin partidas (limpio)", g.hasSaves ? "badge-warn" : "badge-ok"));
    if (g.backup && g.backup.backupIsNewer) {
      badgesBox.appendChild(makeBadge("Respaldo más reciente disponible", "badge-warn"));
    } else if (g.backup && g.backup.exists) {
      badgesBox.appendChild(makeBadge("Respaldo seguro", "badge-ok"));
    }
    if (g.duplicateDirs && g.duplicateDirs.length > 0) {
      badgesBox.appendChild(makeBadge("Otra copia en PC", "badge-warn"));
    }
    if (meta.id === "hulk" && state.hub) {
      badgesBox.appendChild(makeBadge(state.hub.hasVCRedist ? "VC++ x64 OK" : "Falta VC++ x64", state.hub.hasVCRedist ? "badge-ok" : "badge-danger"));
    }
    if (meta.id === "skylanders") {
      badgesBox.appendChild(makeBadge("Español LatAm", "badge-ok"));
    }
    if (meta.id === "gears3") {
      badgesBox.appendChild(makeBadge("DX12 Nativo", "badge-ok"));
    }

    const launchState = $("heroLaunchState");
    launchState.textContent = g.installed ? (updPending ? "Actualización lista" : "Listo") : "Sin detectar";
    launchState.className = `badge ${g.installed && !updPending ? "badge-ok" : "badge-warn"}`;

    const remoteNote = $("heroRemoteNote");
    if (updPending) {
      const notes = remote.latest.notes ? ` — ${remote.latest.notes}` : "";
      remoteNote.textContent = `Nueva versión v${remote.latest.version} (${formatBytes(remote.latest.sizeBytes)})${notes}`;
      remoteNote.classList.remove("hidden");
    } else if (!g.installed) {
      remoteNote.textContent = remote && remote.base
        ? `Disponible para instalar (v${remote.base.version}). Si ya lo tienes en otra carpeta o memoria, pulsa «Ya tengo el juego».`
        : "Si ya tienes este juego guardado en otra carpeta o disco, pulsa «Ya tengo el juego» para vincularlo.";
      remoteNote.classList.remove("hidden");
    } else {
      remoteNote.classList.add("hidden");
    }

    const btnPlay = $("heroBtnPlay");
    btnPlay.classList.toggle("hidden", !g.installed);
    btnPlay.disabled = isLaunching;
    $("heroBtnPlayLabel").textContent = isLaunching ? "INICIANDO..." : `JUGAR ${meta.title.toUpperCase()}`;

    const btnInstallPrimary = $("heroBtnInstallPrimary");
    btnInstallPrimary.classList.toggle("hidden", g.installed);
    const hasRemoteBase = !remote || Boolean(remote.base);
    btnInstallPrimary.disabled = !hasRemoteBase;
    $("heroBtnInstallLabel").textContent = hasRemoteBase
      ? "INSTALAR DESDE SERVIDOR"
      : "SIN PAQUETE EN SERVIDOR";

    $("heroBtnLocateExisting").classList.toggle("hidden", g.installed);

    const btnUpd = $("heroBtnUpdate");
    if (g.installed && remote && remote.latest) {
      if (updPending) {
        btnUpd.classList.remove("hidden");
        $("heroBtnUpdateLabel").textContent = `ACTUALIZAR A v${remote.latest.version} (${formatBytes(remote.latest.sizeBytes)})`;
      } else if (isAdminMode()) {
        btnUpd.classList.remove("hidden");
        $("heroBtnUpdateLabel").textContent = `REAPLICAR v${remote.latest.version}`;
      } else {
        btnUpd.classList.add("hidden");
      }
    } else {
      btnUpd.classList.add("hidden");
    }

    $("heroBtnOpenDir").disabled = !g.installDir;
    $("heroDirInput").value = g.installDir || "";
    if ($("heroGamesRootInput")) $("heroGamesRootInput").value = (state.hub && state.hub.gamesRoot) || "";
    const gfxGroup = $("heroGraphicsGroup");
    const fpsSel = $("heroFpsSelect");
    if (gfxGroup) {
      const supportsGfx = g.installed && (meta.id === "gears3" || meta.id === "skylanders");
      const supportsFps = g.installed && meta.id === "gears3";
      gfxGroup.classList.toggle("hidden", !supportsGfx);
      if (fpsSel) fpsSel.classList.toggle("hidden", !supportsFps);
      if (supportsGfx) {
        api(`/api/hub/graphics?gameId=${encodeURIComponent(meta.id)}`).then((doc) => {
          const sel = $("heroGraphicsSelect");
          const info = $("heroGraphicsGpuInfo");
          if (sel) sel.value = doc.mode === "manual" ? (doc.profile || "lite") : "auto";
          if (fpsSel && supportsFps) {
            const fpsVal = [30, 60, 120].includes(Number(doc.max_fps)) ? String(doc.max_fps) : "0";
            fpsSel.value = fpsVal;
          }
          if (info) {
            const name = doc.gpu_name ? `${doc.gpu_name}` : "GPU auto";
            const vram = doc.dedicated_vram_mib ? ` (${doc.dedicated_vram_mib} MB VRAM)` : "";
            const active = doc.mode === "manual" ? doc.profile : `auto → ${doc.profile || "lite"}`;
            const fpsTxt = supportsFps ? ` • FPS: ${[30, 60, 120].includes(Number(doc.max_fps)) ? doc.max_fps : "auto"}` : "";
            info.textContent = `${name}${vram} • perfil activo: ${active}${fpsTxt}`;
          }
        }).catch(() => {});
      }
    }

    const dupWarn = $("heroDuplicateWarn");
    if (g.duplicateDirs && g.duplicateDirs.length > 0) {
      dupWarn.textContent = `⚠ Se detectó otra copia instalada en: ${g.duplicateDirs.join(" | ")}. Se eligió la de progreso más reciente; elimina copias viejas para evitar confusiones.`;
      dupWarn.classList.remove("hidden");
    } else {
      dupWarn.classList.add("hidden");
    }

    const bkpInfo = $("heroBackupInfo");
    const btnBkp = $("heroBtnBackupNow");
    const btnRest = $("heroBtnRestoreBackup");
    const bkp = g.backup || {};
    btnBkp.disabled = !g.installed || !g.hasSaves;
    btnRest.disabled = !g.installed || !bkp.exists;
    btnRest.className = bkp.backupIsNewer ? "btn btn-primary btn-sm" : "btn btn-secondary btn-sm";
    if (bkp.exists) {
      const stamp = bkp.backedUpAt ? new Date(bkp.backedUpAt).toLocaleString() : "";
      bkpInfo.textContent = bkp.backupIsNewer
        ? `⚠ Hay un respaldo más reciente en AppData (${bkp.fileCount} archivos • ${stamp}). Pulsa Restaurar si retrocedió tu partida.`
        : `Protegido en AppData (${bkp.fileCount} archivos • ${stamp}).`;
    } else {
      bkpInfo.textContent = g.hasSaves
        ? "Se respaldará automático al abrir/cerrar el juego."
        : "Sin respaldo guardado todavía.";
    }

    if (isAdminMode()) {
      const rBox = $("heroRemoteInfo");
      if (remote) {
        const baseSrc = remote.base && remote.base.externalUrl ? "Google Drive" : "Servidor";
        const baseSize = remote.base && remote.base.sizeBytes > 0 ? formatBytes(remote.base.sizeBytes) : "tamaño dinámico";
        const baseTxt = remote.base
          ? `Base (${baseSrc}): v${remote.base.version} (${baseSize})`
          : "Base: no publicada aún";
        const patchTxt = remote.latest
          ? `Último parche: v${remote.latest.version} (${formatBytes(remote.latest.sizeBytes)} • ${remote.latest.notes || ""})`
          : "Sin parches extra";
        rBox.textContent = `${baseTxt} | ${patchTxt}`;
      } else if (state.catalogErr) {
        rBox.textContent = `Error servidor: ${state.catalogErr}`;
      } else {
        rBox.textContent = "Servidor: pulsa Conectar arriba para revisar versiones y parches.";
      }
    }

    const showOpts = Boolean(state.optionsExpandedById[meta.id]) || (!g.installed && isAdminMode());
    $("heroOptionsDrawer").classList.toggle("hidden", !showOpts);
    $("heroBtnToggleOptions").textContent = isAdminMode()
      ? (showOpts ? "⚙ Ocultar opciones" : "⚙ Opciones / Parches")
      : (showOpts ? "📁 Ocultar carpeta" : "📁 Carpeta del juego");
  }

  function updateServerStatusPill() {
    const badge = $("serverStatusBadge");
    if (state.catalog) {
      badge.textContent = "● Conectado";
      badge.className = "conn-pill conn-ok";
    } else if (state.catalogErr) {
      badge.textContent = "○ Sin conexión";
      badge.className = "conn-pill conn-off";
    } else if (state.hub && state.hub.serverConnected) {
      badge.textContent = "Conectando...";
      badge.className = "conn-pill";
    } else {
      badge.textContent = "Modo local";
      badge.className = "conn-pill";
    }
  }

  function isNewerVersion(remoteVer, localVer) {
    const clean = (v) => String(v || "").trim().replace(/^v/i, "");
    const r = clean(remoteVer);
    const l = clean(localVer);
    if (!r || !l || r === l) return false;
    const rp = r.split(".");
    const lp = l.split(".");
    const len = Math.max(rp.length, lp.length);
    for (let i = 0; i < len; i++) {
      const rn = /^\d+$/.test(rp[i] || "0") ? parseInt(rp[i] || "0", 10) : NaN;
      const ln = /^\d+$/.test(lp[i] || "0") ? parseInt(lp[i] || "0", 10) : NaN;
      if (Number.isNaN(rn) || Number.isNaN(ln)) return r !== l;
      if (rn !== ln) return rn > ln;
    }
    return false;
  }

  function collectPendingUpdates() {
    const items = [];
    const hubCat = state.catalog && state.catalog.gamehub;
    const hubLatest = hubCat && hubCat.latest;
    const currentVer = state.hub && state.hub.hubVersion ? String(state.hub.hubVersion).trim() : "";
    if (hubLatest && isNewerVersion(hubLatest.version, currentVer)) {
      items.push({
        kind: "gamehub",
        id: "gamehub",
        title: "Kuribox",
        subtitle: `v${currentVer} → v${hubLatest.version}`,
        version: hubLatest.version,
        sizeBytes: hubLatest.sizeBytes || 0,
        notes: hubLatest.notes || "Descarga automática y reinicio rápido sin tocar tus juegos ni partidas.",
        icon: "assets/hub.png",
        btnLabel: "⬇ Actualizar Kuribox"
      });
    }

    for (const meta of GAMES_META) {
      const g = state.hub && state.hub.games && state.hub.games[meta.id];
      const remote = state.catalog && state.catalog[meta.id];
      if (g && remote && hasPendingUpdate(g, remote)) {
        const curV = g.installedVersion ? `v${g.installedVersion}` : "Instalado";
        items.push({
          kind: "game",
          id: meta.id,
          title: meta.title,
          subtitle: `${curV} → v${remote.latest.version}`,
          version: remote.latest.version,
          sizeBytes: remote.latest.sizeBytes || 0,
          notes: remote.latest.notes || "Parche de actualización ligero (sin tocar partidas).",
          icon: meta.icon,
          btnLabel: `⬇ Actualizar v${remote.latest.version}`
        });
      }
    }
    return items;
  }

  function buildUpdatesSignature(items) {
    return items.map((it) => `${it.id}@${it.version}`).join("|");
  }

  function closeUpdateModal(rememberDismiss = true) {
    const overlay = $("updateFloatOverlay");
    if (!overlay || overlay.classList.contains("hidden")) return;
    if (rememberDismiss) {
      const sig = buildUpdatesSignature(collectPendingUpdates());
      if (sig) state.updateModalDismissedKey = sig;
    }
    overlay.classList.add("hidden");
  }

  async function triggerGameUpdateRemote(gameId) {
    playXboxSfx("confirm");
    closeUpdateModal(false);
    try {
      setBusy(true);
      await api("/api/hub/update-remote", "POST", {
        gameId,
        serverUrl: isAdminMode() ? $("serverUrlInput").value.trim() : "",
        createShortcuts: false
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  }

  async function triggerHubSelfUpdate() {
    playXboxSfx("confirm");
    closeUpdateModal(false);
    try {
      setBusy(true);
      await api("/api/hub/self-update", "POST", {
        serverUrl: isAdminMode() ? $("serverUrlInput").value.trim() : ""
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  }

  function renderUpdateFloatContents(items) {
    const listBox = $("updateFloatList");
    if (!listBox) return;
    listBox.innerHTML = "";
    const count = items.length;
    $("updateFloatTitle").textContent = count === 1
      ? "¡Nueva actualización disponible!"
      : `${count} actualizaciones disponibles`;
    const speech = $("updateMascotSpeech");
    if (speech && items[0]) {
      speech.textContent = `¡Kuri-kuri! En mi monitor ya tengo listas las notas de ${items[0].title} (${items[0].subtitle}):`;
    }

    for (const item of items) {
      const row = document.createElement("div");
      row.className = "update-float-item";

      const img = document.createElement("img");
      img.className = "update-float-icon";
      img.src = item.icon;
      img.alt = item.title;

      const info = document.createElement("div");
      info.className = "update-float-info";

      const head = document.createElement("div");
      head.className = "update-float-item-head";

      const nameEl = document.createElement("strong");
      nameEl.textContent = item.title;
      const verBadge = document.createElement("span");
      verBadge.className = "badge badge-warn";
      verBadge.textContent = item.sizeBytes > 0
        ? `${item.subtitle} • ${formatBytes(item.sizeBytes)}`
        : item.subtitle;
      head.append(nameEl, verBadge);

      const notesLabel = document.createElement("div");
      notesLabel.className = "update-notes-label";
      notesLabel.textContent = "Notas del parche:";

      const notesEl = document.createElement("p");
      notesEl.className = "muted-small update-notes-text";
      notesEl.textContent = item.notes;
      info.append(head, notesLabel, notesEl);

      const actBtn = document.createElement("button");
      actBtn.type = "button";
      actBtn.className = item.kind === "gamehub" ? "btn btn-primary btn-sm" : "btn btn-update-hero btn-sm";
      actBtn.textContent = item.btnLabel;
      actBtn.addEventListener("click", () => {
        if (item.kind === "gamehub") triggerHubSelfUpdate();
        else triggerGameUpdateRemote(item.id);
      });

      row.append(img, info, actBtn);
      listBox.appendChild(row);
    }
  }

  function timeOfDayGreeting() {
    const h = new Date().getHours();
    if (h >= 5 && h < 12) return "¡Buenos días! Todo listo para jugar";
    if (h >= 12 && h < 19) return "¡Buenas tardes! Todo listo para jugar";
    return "¡Buenas noches! Todo listo para jugar";
  }

  function closeWelcomeModal() {
    const overlay = $("welcomeFloatOverlay");
    if (!overlay || overlay.classList.contains("hidden")) return;
    overlay.classList.add("hidden");
  }

  function resolveCurrentPatchNotes() {
    const hubVer = state.hub && state.hub.hubVersion ? String(state.hub.hubVersion).trim() : "";
    const hubCat = state.catalog && state.catalog.gamehub;
    if (hubCat && Array.isArray(hubCat.releases)) {
      const match = hubCat.releases.find((r) => String(r.version || "").trim() === hubVer);
      if (match && match.notes && String(match.notes).trim()) {
        return String(match.notes).trim();
      }
    }
    if (state.hub && state.hub.hubNotes && String(state.hub.hubNotes).trim()) {
      return String(state.hub.hubNotes).trim();
    }
    return "• Mascota Kuriboh Alado en PC con avisos flotantes y mejoras de estabilidad.";
  }

  function openWelcomeModal() {
    const overlay = $("welcomeFloatOverlay");
    const grid = $("welcomeGamesGrid");
    if (!overlay || !grid || !state.hub) return;

    const games = state.hub.games || {};
    const installedCount = GAME_IDS.filter((id) => games[id] && games[id].installed).length;
    const hubVer = state.hub.hubVersion ? `v${state.hub.hubVersion}` : "";

    $("welcomeFloatTitle").textContent = timeOfDayGreeting();
    $("welcomeMascotSpeech").textContent = installedCount > 0
      ? `¡Kuri-kuri! Ya tengo en mi PC las notas del parche ${hubVer} y ${installedCount} de ${GAME_IDS.length} juegos listos.`
      : `¡Kuri! Estoy revisando tu PC en Kuribox ${hubVer}. Instala o vincula tus juegos cuando quieras.`;
    $("welcomeSummaryText").textContent = state.hub.serverConnected
      ? `Kuribox ${hubVer} conectado • Tus partidas y configuraciones están protegidas.`
      : `Kuribox ${hubVer} • Tus partidas y configuraciones locales están protegidas.`;
    if ($("welcomePatchVer")) $("welcomePatchVer").textContent = hubVer;
    if ($("welcomePatchNotesBody")) $("welcomePatchNotesBody").textContent = resolveCurrentPatchNotes();

    grid.innerHTML = "";
    for (const meta of GAMES_META) {
      const g = games[meta.id] || {};
      const row = document.createElement("div");
      row.className = "welcome-game-chip";

      const img = document.createElement("img");
      img.src = meta.icon;
      img.alt = meta.title;

      const name = document.createElement("strong");
      name.textContent = meta.title;

      const pill = document.createElement("span");
      pill.className = `badge ${g.installed ? "badge-ok" : "badge-warn"}`;
      pill.textContent = g.installed
        ? (g.installedVersion ? `Listo • v${g.installedVersion}` : "Listo para jugar")
        : "Disponible";

      row.append(img, name, pill);
      grid.appendChild(row);
    }

    overlay.classList.remove("hidden");
    playXboxSfx("tab");
  }

  function maybeShowStartupGreeting() {
    if (state.introActive || state.welcomeShown || !state.hub) return;
    if (!state.initialCatalogSettled) return;
    const updateOverlay = $("updateFloatOverlay");
    if (updateOverlay && !updateOverlay.classList.contains("hidden")) {
      state.welcomeShown = true;
      return;
    }
    if (collectPendingUpdates().length > 0) {
      state.welcomeShown = true;
      return;
    }
    state.welcomeShown = true;
    openWelcomeModal();
  }

  function maybeShowUpdateModal(force = false) {
    const overlay = $("updateFloatOverlay");
    const pill = $("btnOpenUpdatesFloat");
    if (!overlay) return;

    const items = collectPendingUpdates();
    if (pill) {
      pill.classList.toggle("hidden", items.length === 0);
      const countEl = $("updatesPillCount");
      if (countEl) countEl.textContent = String(items.length);
    }

    if (items.length === 0) {
      overlay.classList.add("hidden");
      state.pendingPopupAfterIntro = false;
      return;
    }

    renderUpdateFloatContents(items);
    const sig = buildUpdatesSignature(items);
    if (!force && state.updateModalDismissedKey === sig) {
      return;
    }
    if (state.introActive) {
      state.pendingPopupAfterIntro = true;
      return;
    }
    closeWelcomeModal();
    state.welcomeShown = true;
    overlay.classList.remove("hidden");
    playXboxSfx("tab");
  }

  function renderHubUpdateBanner() {
    maybeShowUpdateModal(false);
  }

  function renderLibrary() {
    const list = filteredMetaList();
    renderBladeStack(list);
    renderPedestalAndActions();
    updateServerStatusPill();
    renderHubUpdateBanner();
  }

  $("gameFilterInput").addEventListener("input", renderLibrary);

  $("heroBtnPlay").addEventListener("click", () => launchGame(state.selectedGameId));

  $("heroBtnToggleOptions").addEventListener("click", () => {
    playXboxSfx("nav");
    const id = state.selectedGameId;
    state.optionsExpandedById[id] = !state.optionsExpandedById[id];
    renderPedestalAndActions();
  });

  $("heroBtnOpenDir").addEventListener("click", async () => {
    const target = $("heroDirInput").value.trim();
    if (!target) return;
    await api("/api/hub/open-target", "POST", { target });
  });

  $("heroBtnBrowseDir").addEventListener("click", async () => {
    const res = await api("/api/hub/pick-folder", "POST");
    if (!res.path) return;
    $("heroDirInput").value = res.path;
    await api("/api/hub/config", "POST", { dirs: { [state.selectedGameId]: res.path } });
    await refreshState();
  });

  $("heroBtnLocateExisting").addEventListener("click", () => $("heroBtnBrowseDir").click());

  $("heroDirInput").addEventListener("change", async () => {
    const val = $("heroDirInput").value.trim();
    if (!val) return;
    await api("/api/hub/config", "POST", { dirs: { [state.selectedGameId]: val } });
    await refreshState();
  });

  $("heroBtnBackupNow").addEventListener("click", async () => {
    playXboxSfx("confirm");
    try {
      await api("/api/hub/backup-progress", "POST", { gameId: state.selectedGameId });
      await refreshState();
    } catch (err) {
      alert(err.message);
    }
  });

  $("heroBtnRestoreBackup").addEventListener("click", async () => {
    if (!confirm("¿Restaurar la partida desde el respaldo guardado en AppData?")) return;
    playXboxSfx("confirm");
    try {
      await api("/api/hub/restore-progress", "POST", { gameId: state.selectedGameId });
      await refreshState();
    } catch (err) {
      alert(err.message);
    }
  });

  async function installFromConnectedServer() {
    const id = state.selectedGameId;
    playXboxSfx("confirm");
    let gamesRoot = (state.hub && state.hub.gamesRoot ? state.hub.gamesRoot : "").trim();
    if (!gamesRoot) {
      try {
        const picked = await api("/api/hub/pick-folder", "POST");
        if (!picked || !picked.path) return;
        gamesRoot = picked.path.trim();
        await api("/api/hub/config", "POST", { gamesRoot });
        if (state.hub) state.hub.gamesRoot = gamesRoot;
        if ($("heroGamesRootInput")) $("heroGamesRootInput").value = gamesRoot;
      } catch (err) {
        alert(err.message);
        return;
      }
    }
    try {
      setBusy(true);
      await api("/api/hub/install-remote", "POST", {
        gameId: id,
        serverUrl: isAdminMode() ? $("serverUrlInput").value.trim() : "",
        dstDir: gamesRoot,
        createShortcuts: true
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  }

  if ($("heroBtnSaveGraphics")) {
    $("heroBtnSaveGraphics").addEventListener("click", async () => {
      const id = state.selectedGameId;
      const val = $("heroGraphicsSelect") ? $("heroGraphicsSelect").value : "auto";
      const payload = val === "auto"
        ? { gameId: id, mode: "auto" }
        : { gameId: id, mode: "manual", profile: val };
      const fpsSel = $("heroFpsSelect");
      if (id === "gears3" && fpsSel) {
        payload.max_fps = parseInt(fpsSel.value, 10) || 0;
      }
      try {
        const doc = await api("/api/hub/graphics", "POST", payload);
        playXboxSfx("confirm");
        const info = $("heroGraphicsGpuInfo");
        if (info) {
          const name = doc.gpu_name || "GPU auto";
          const fpsTxt = id === "gears3"
            ? ` • FPS: ${[30, 60, 120].includes(Number(doc.max_fps)) ? doc.max_fps : "auto"}`
            : "";
          info.textContent = `✔ Guardado (${doc.mode === "manual" ? doc.profile : "auto"}${fpsTxt}) • ${name}. Se aplica al iniciar el juego (o F1 / Back+Start en juego).`;
        }
      } catch (err) {
        alert(err.message);
      }
    });
  }

  if ($("heroBtnBrowseGamesRoot")) {
    $("heroBtnBrowseGamesRoot").addEventListener("click", async () => {
      playXboxSfx("nav");
      const picked = await api("/api/hub/pick-folder", "POST");
      if (!picked || !picked.path) return;
      const root = picked.path.trim();
      await api("/api/hub/config", "POST", { gamesRoot: root });
      await refreshState();
    });
  }

  $("heroBtnInstallPrimary").addEventListener("click", installFromConnectedServer);
  $("heroBtnInstallRemote").addEventListener("click", installFromConnectedServer);

  $("heroBtnInstallLocal").addEventListener("click", async () => {
    if (!isAdminMode()) return;
    const id = state.selectedGameId;
    const picked = await api("/api/hub/pick-open-zip", "POST");
    if (!picked.path) return;
    try {
      setBusy(true);
      await api("/api/hub/install-local", "POST", {
        gameId: id,
        dstDir: $("heroDirInput").value.trim(),
        zipPath: picked.path,
        createShortcuts: true
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  $("heroBtnUpdate").addEventListener("click", () => {
    triggerGameUpdateRemote(state.selectedGameId);
  });

  $("heroBtnUpdateLocal").addEventListener("click", async () => {
    if (!isAdminMode()) return;
    const id = state.selectedGameId;
    const picked = await api("/api/hub/pick-open-zip", "POST");
    if (!picked.path) return;
    try {
      setBusy(true);
      await api("/api/hub/update-local", "POST", {
        gameId: id,
        zipPath: picked.path,
        createShortcuts: false
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  $("heroBtnInstallUrl").addEventListener("click", async () => {
    if (!isAdminMode()) return;
    const id = state.selectedGameId;
    const rawUrl = $("heroDriveUrlInput").value.trim();
    if (!rawUrl) return alert("Pega primero el enlace de Google Drive o HTTPS del .zip.");
    try {
      setBusy(true);
      await api("/api/hub/install-url", "POST", {
        gameId: id,
        dstDir: $("heroDirInput").value.trim(),
        downloadUrl: rawUrl,
        createShortcuts: true
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  async function refreshState() {
    const first = !state.hub;
    const data = await api("/api/hub/state");
    state.hub = data;
    state.appMode = data.appMode === "admin" ? "admin" : "user";
    applyModeVisibility();

    $("vcAlert").classList.toggle("hidden", Boolean(data.hasVCRedist));
    if (first) {
      if (isAdminMode()) $("serverUrlInput").value = data.serverUrl || "";
      $("hostNameInput").value = data.hostName || "";
    }

    if (!state.selectedAutoPicked && data.games) {
      const firstInstalled = GAME_IDS.find((id) => data.games[id] && data.games[id].installed);
      if (firstInstalled) {
        state.selectedGameId = firstInstalled;
      }
      state.selectedAutoPicked = true;
    }

    const hints = (data.ipHints || []).join(" • ");
    $("ipHintsBox").textContent = hints ? `IPs aquí: ${hints}` : "Introduce tu IP de Tailscale / ZeroTier / Radmin VPN.";

    const pgrIP = data.games.pgr2 && data.games.pgr2.joinIp ? data.games.pgr2.joinIp : "";
    const g3IP = data.gears3JoinIp || "";
    const parts = [];
    if (pgrIP) parts.push(`PGR2: ${pgrIP}`);
    if (g3IP) parts.push(`Gears 3: ${g3IP}`);
    if (isAdminMode()) {
      $("currentJoinBox").textContent = parts.length
        ? `Salas fijas • ${parts.join(" | ")}`
        : "join_ip actual: (vacío — modo normal / anfitrión)";
    } else {
      $("currentJoinBox").textContent = parts.length
        ? `Conectado • ${parts.join(" | ")}`
        : "Estado: Modo individual / Anfitrión";
    }

    renderLibrary();

    if (first && data.serverConnected) {
      refreshCatalog(2).catch(() => {});
    } else if (first) {
      state.initialCatalogSettled = true;
      maybeShowStartupGreeting();
    }
  }

  async function refreshCatalog(retriesLeft = 0) {
    const srvParam = isAdminMode() ? $("serverUrlInput").value.trim() : "";
    if (isAdminMode() && !srvParam && !(state.hub && state.hub.serverConnected)) return;
    try {
      const q = srvParam ? `?serverUrl=${encodeURIComponent(srvParam)}` : "";
      const cat = await api(`/api/hub/catalog${q}`);
      state.catalog = cat;
      state.catalogErr = "";
      state.initialCatalogSettled = true;
      renderLibrary();
      maybeShowStartupGreeting();
    } catch (err) {
      if (retriesLeft > 0) {
        const delayMs = retriesLeft === 2 ? 1500 : 3000;
        setTimeout(() => refreshCatalog(retriesLeft - 1), delayMs);
        return;
      }
      state.catalogErr = err.message;
      state.initialCatalogSettled = true;
      renderLibrary();
      maybeShowStartupGreeting();
    }
  }

  $("btnUserCheckUpdates").addEventListener("click", async () => {
    playXboxSfx("tab");
    state.updateModalDismissedKey = "";
    $("progressPhase").textContent = "Buscando";
    $("progressDetail").textContent = "Revisando juegos en tus discos y buscando actualizaciones...";
    await refreshState().catch(() => {});
    await refreshCatalog(1);
    if (!$("tab-online").classList.contains("hidden")) {
      await loadRooms().catch(() => {});
    }
    if (!state.catalogErr) {
      $("progressPhase").textContent = "Conectado";
      $("progressDetail").textContent = "Catálogo de actualizaciones al día.";
      maybeShowUpdateModal(true);
    } else {
      $("progressPhase").textContent = "Sin conexión";
      $("progressDetail").textContent = state.catalogErr;
    }
  });

  $("btnOpenUpdatesFloat").addEventListener("click", () => {
    playXboxSfx("tab");
    maybeShowUpdateModal(true);
  });
  $("btnOpenWelcomeFloat").addEventListener("click", () => {
    playXboxSfx("tab");
    openWelcomeModal();
  });
  $("btnCloseUpdateFloat").addEventListener("click", () => {
    playXboxSfx("nav");
    closeUpdateModal(true);
  });
  $("btnXUpdateFloat").addEventListener("click", () => {
    playXboxSfx("nav");
    closeUpdateModal(true);
  });
  $("updateFloatOverlay").addEventListener("click", (e) => {
    if (e.target === $("updateFloatOverlay")) {
      playXboxSfx("nav");
      closeUpdateModal(true);
    }
  });
  $("btnStartWelcomeFloat").addEventListener("click", () => {
    playXboxSfx("confirm");
    closeWelcomeModal();
  });
  $("btnCloseWelcomeFloat").addEventListener("click", () => {
    playXboxSfx("nav");
    closeWelcomeModal();
  });
  $("btnXWelcomeFloat").addEventListener("click", () => {
    playXboxSfx("nav");
    closeWelcomeModal();
  });
  $("welcomeFloatOverlay").addEventListener("click", (e) => {
    if (e.target === $("welcomeFloatOverlay")) {
      playXboxSfx("nav");
      closeWelcomeModal();
    }
  });

  function renderProgress(snap) {
    const fill = $("progressFill");
    fill.classList.remove("done", "error", "indeterminate");
    let pct = 0;
    const hasBytes = snap.totalBytes > 0;
    const hasFiles = snap.totalFiles > 0;
    if (hasBytes) pct = Math.min(100, Math.round((snap.doneBytes / snap.totalBytes) * 100));
    else if (hasFiles && snap.doneFiles > 0) pct = Math.min(100, Math.round((snap.doneFiles / snap.totalFiles) * 100));
    else if (!snap.running && snap.resultMsg) pct = 100;

    if (snap.running && !hasBytes && !(hasFiles && snap.doneFiles > 0)) {
      fill.classList.add("indeterminate");
      fill.style.width = "100%";
    } else {
      fill.style.width = `${pct}%`;
    }

    $("progressPhase").textContent = snap.phase || "Listo";
    if (hasBytes) {
      $("progressStats").textContent = `${pct}% • ${formatBytes(snap.doneBytes)} / ${formatBytes(snap.totalBytes)}`;
    } else if (snap.doneBytes > 0) {
      $("progressStats").textContent = `${formatBytes(snap.doneBytes)} descargados`;
    } else if (snap.running) {
      $("progressStats").textContent = "...";
    } else {
      $("progressStats").textContent = `${pct}%`;
    }

    if (snap.running) {
      $("progressDetail").textContent = snap.currentFile ? `Procesando: ${snap.currentFile}` : (snap.phase || "Trabajando...");
      $("progressMessage").textContent = "";
      if ($("btnCancelOp")) $("btnCancelOp").classList.remove("hidden");
      setBusy(true);
      return;
    }
    if ($("btnCancelOp")) $("btnCancelOp").classList.add("hidden");
    setBusy(false);
    if (snap.errorMsg) {
      fill.classList.remove("indeterminate");
      fill.classList.add("error");
      $("progressPhase").textContent = "Error";
      $("progressDetail").textContent = snap.errorMsg;
      return;
    }
    if (snap.resultMsg) {
      fill.classList.remove("indeterminate");
      fill.style.width = "100%";
      fill.classList.add("done");
      $("progressPhase").textContent = "Completado";
      $("progressDetail").textContent = snap.resultMsg;
      $("progressMessage").textContent = snap.outputPath || "";
      refreshState().then(() => refreshCatalog(0)).catch(() => {});
    }
  }

  function startPolling() {
    if (state.pollTimer) clearInterval(state.pollTimer);
    let sawActive = false;
    let idleTicks = 0;
    const tick = async () => {
      try {
        const snap = await api("/api/hub/progress");
        if (snap.running) {
          sawActive = true;
          idleTicks = 0;
        } else {
          idleTicks++;
        }
        renderProgress(snap);
        const finished = !snap.running && (sawActive || Boolean(snap.resultMsg) || Boolean(snap.errorMsg) || idleTicks >= 4);
        if (finished && state.pollTimer) {
          clearInterval(state.pollTimer);
          state.pollTimer = null;
        }
      } catch (err) {
        console.error(err);
      }
    };
    tick();
    state.pollTimer = setInterval(tick, 350);
  }

  $("btnSaveServer").addEventListener("click", async () => {
    if (!isAdminMode()) return;
    await api("/api/hub/config", "POST", {
      serverUrl: $("serverUrlInput").value.trim(),
      hostName: $("hostNameInput").value.trim()
    });
    await refreshState();
    await refreshCatalog(0);
  });

  $("btnRefreshCatalog").addEventListener("click", async () => {
    if (!isAdminMode()) return;
    await api("/api/hub/config", "POST", { serverUrl: $("serverUrlInput").value.trim() });
    await refreshCatalog(0);
  });

  $("btnVCRedist").addEventListener("click", () => api("/api/hub/open-vcredist", "POST"));

  if ($("btnCancelOp")) {
    $("btnCancelOp").addEventListener("click", async () => {
      $("btnCancelOp").disabled = true;
      $("progressPhase").textContent = "Cancelando...";
      try {
        await api("/api/hub/cancel", "POST");
      } catch (_) {}
      setTimeout(() => { if ($("btnCancelOp")) $("btnCancelOp").disabled = false; }, 1000);
    });
  }

  // Console Keyboard Navigation
  document.addEventListener("keydown", (e) => {
    if (state.introActive) {
      if (e.key === "Escape" || e.key === " " || e.key === "Enter") {
        e.preventDefault();
        dismissXboxIntro();
      }
      return;
    }
    const updateOverlay = $("updateFloatOverlay");
    if (updateOverlay && !updateOverlay.classList.contains("hidden")) {
      if (e.key === "Escape") {
        e.preventDefault();
        playXboxSfx("nav");
        closeUpdateModal(true);
      }
      return;
    }
    const welcomeOverlay = $("welcomeFloatOverlay");
    if (welcomeOverlay && !welcomeOverlay.classList.contains("hidden")) {
      if (e.key === "Escape" || e.key === "Enter") {
        e.preventDefault();
        playXboxSfx(e.key === "Enter" ? "confirm" : "nav");
        closeWelcomeModal();
      }
      return;
    }
    if ($("tab-library").classList.contains("hidden")) return;
    const tag = (e.target && e.target.tagName) || "";
    if (tag === "INPUT" || tag === "SELECT" || tag === "TEXTAREA") return;

    const list = filteredMetaList();
    if (list.length === 0) return;
    const idx = Math.max(0, list.findIndex((m) => m.id === state.selectedGameId));
    if (e.key === "ArrowDown") {
      e.preventDefault();
      selectGame(list[(idx + 1) % list.length].id);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      selectGame(list[(idx - 1 + list.length) % list.length].id);
    } else if (e.key === "Enter") {
      e.preventDefault();
      const g = state.hub && state.hub.games && state.hub.games[state.selectedGameId];
      if (g && g.installed) launchGame(state.selectedGameId);
      else if (g) installFromConnectedServer();
    }
  });

  // Tab 2: Placas PGR2
  function selectedPlate() {
    return state.plates.find((p) => p.id === state.selectedPlateId) || state.plates[0] || null;
  }

  function syncColorPair(pickerId, hexId) {
    $(pickerId).addEventListener("input", () => {
      $(hexId).value = $(pickerId).value.toUpperCase();
      drawPlateCanvasPreview();
    });
    $(hexId).addEventListener("input", () => {
      const v = $(hexId).value.trim();
      if (/^#[0-9a-fA-F]{6}$/.test(v)) {
        $(pickerId).value = v;
        drawPlateCanvasPreview();
      }
    });
  }
  syncColorPair("plateTextColor", "plateTextHex");
  syncColorPair("plateBgColor", "plateBgHex");

  function drawPlateCanvasPreview() {
    const plate = selectedPlate();
    const canvas = $("plateCanvasPreview");
    const ctx = canvas.getContext("2d");
    const targetW = plate ? plate.width : 128;
    const targetH = plate ? plate.height : 64;
    const scale = 3;
    canvas.width = targetW * scale;
    canvas.height = targetH * scale;
    $("plateCanvasSize").textContent = `${targetW}×${targetH}`;

    const bg = /^#[0-9a-fA-F]{6}$/.test($("plateBgHex").value.trim()) ? $("plateBgHex").value.trim() : "#101712";
    ctx.fillStyle = bg;
    ctx.fillRect(0, 0, canvas.width, canvas.height);

    const img = state.plateImgObj;
    if (img) {
      const fit = $("plateFitMode").value;
      const cw = canvas.width;
      const ch = canvas.height;
      const iw = img.naturalWidth || img.width;
      const ih = img.naturalHeight || img.height;
      if (fit === "stretch") {
        ctx.drawImage(img, 0, 0, cw, ch);
      } else if (fit === "contain") {
        const s = Math.min(cw / iw, ch / ih);
        const rw = iw * s;
        const rh = ih * s;
        ctx.drawImage(img, (cw - rw) / 2, (ch - rh) / 2, rw, rh);
      } else {
        const s = Math.max(cw / iw, ch / ih);
        const sw = cw / s;
        const sh = ch / s;
        ctx.drawImage(img, (iw - sw) / 2, (ih - sh) / 2, sw, sh, 0, 0, cw, ch);
      }
    } else {
      ctx.fillStyle = "#8EAA82";
      ctx.font = "600 13px 'Segoe UI', sans-serif";
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillText("Sin imagen nueva cargada", canvas.width / 2, canvas.height / 2);
    }

    const sample = $("plateSampleText").value.trim();
    if (sample && plate && plate.iniKey) {
      const textCol = /^#[0-9a-fA-F]{6}$/.test($("plateTextHex").value.trim()) ? $("plateTextHex").value.trim() : "#000000";
      ctx.fillStyle = textCol;
      ctx.font = `700 ${targetH >= 64 ? 32 : 24}px 'Segoe UI', sans-serif`;
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      const px = (plate.plateX / 128) * canvas.width;
      const py = (plate.plateY / (targetH >= 64 ? 64 : 32)) * canvas.height;
      ctx.fillText(sample, px, py + (targetH >= 64 ? 12 : 4));
    }
  }

  function renderSelectedPlateDetails() {
    const plate = selectedPlate();
    if (!plate) return;
    $("plateSelectedMeta").textContent = isAdminMode()
      ? `${plate.width}×${plate.height} • tex[${plate.texIndex}]${plate.iniKey ? ` • ${plate.iniKey}` : " • sin texto INI"}`
      : `${plate.width}×${plate.height} px • Ciudad`;
    $("plateSelectedTitle").textContent = plate.cityName;

    const status = $("plateSelectedStatus");
    if (!state.platesInstalled) {
      status.textContent = "Sin PGR2 local";
      status.className = "badge badge-warn";
    } else if (plate.customized) {
      status.textContent = "Personalizada";
      status.className = "badge badge-warn";
    } else {
      status.textContent = "Original";
      status.className = "badge badge-ok";
    }

    const col = plate.currentColor || plate.defaultColor || "#000000";
    $("plateTextColor").value = col;
    $("plateTextHex").value = col.toUpperCase();
    $("plateTextColor").disabled = !plate.iniKey;
    $("plateTextHex").disabled = !plate.iniKey;

    if (state.platesInstalled) {
      const rev = state.plateRev;
      $("plateImgCurrent").src = `/api/hub/pgr2/plates/image?id=${encodeURIComponent(plate.id)}&source=current&r=${rev}`;
      $("plateImgOriginal").src = `/api/hub/pgr2/plates/image?id=${encodeURIComponent(plate.id)}&source=${plate.hasBackup ? "original" : "current"}&r=${rev}`;
    } else {
      $("plateImgCurrent").removeAttribute("src");
      $("plateImgOriginal").removeAttribute("src");
    }

    $("btnApplyPlate").disabled = !state.platesInstalled;
    $("btnRestoreOnePlate").disabled = !state.platesInstalled || !plate.hasBackup;
    $("btnRestoreAllPlates").disabled = !state.platesInstalled || !state.plates.some((p) => p.hasBackup);
    $("btnLaunchFromPlates").classList.toggle("hidden", !state.platesInstalled);
    drawPlateCanvasPreview();
  }

  function renderPlateList() {
    const box = $("plateList");
    box.innerHTML = "";
    state.plates.forEach((plate) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = `plate-item${plate.id === state.selectedPlateId ? " active" : ""}`;

      if (state.platesInstalled) {
        const img = document.createElement("img");
        img.className = "plate-item-thumb";
        img.alt = plate.cityName;
        img.src = `/api/hub/pgr2/plates/image?id=${encodeURIComponent(plate.id)}&source=current&r=${state.plateRev}`;
        btn.appendChild(img);
      }

      const info = document.createElement("div");
      info.className = "plate-item-info";
      const title = document.createElement("div");
      title.className = "plate-item-title";
      title.textContent = plate.cityName;
      const meta = document.createElement("div");
      meta.className = "mono muted-small";
      meta.textContent = `${plate.width}×${plate.height} • ${plate.customized ? "Personalizada" : "Original"}`;
      info.append(title, meta);

      btn.appendChild(info);
      btn.addEventListener("click", () => {
        playXboxSfx("nav");
        state.selectedPlateId = plate.id;
        renderPlateList();
        renderSelectedPlateDetails();
        renderProfilePlateControls();
      });
      box.appendChild(btn);
    });
  }

  function renderProfilePlateControls() {
    const sel = $("plateProfileSelect");
    const status = $("plateProfileStatus");
    const note = $("plateProfileNote");
    const saveBtn = $("btnSavePlateText");
    const profiles = state.plateProfiles || [];

    sel.innerHTML = "";
    if (!state.platesInstalled || profiles.length === 0) {
      const opt = document.createElement("option");
      opt.value = "";
      opt.textContent = state.platesInstalled ? "Sin perfiles creados aún" : "Sin PGR2 instalado";
      sel.appendChild(opt);
      sel.disabled = true;
      saveBtn.disabled = true;
      status.textContent = state.platesInstalled ? "Crea un perfil en PGR2" : "Sin PGR2 local";
      status.className = "badge badge-warn";
      note.textContent = state.platesInstalled
        ? "Aún no existe un perfil guardado en PGR2. Entra al juego una vez para crear tu perfil y vuelve aquí."
        : "Instala primero Project Gotham Racing 2 para modificar la matrícula.";
      drawPlateCanvasPreview();
      return;
    }

    profiles.forEach((p) => {
      const opt = document.createElement("option");
      opt.value = p.id;
      opt.textContent = `${p.name} • ${p.plateText || "PGR 2"}`;
      sel.appendChild(opt);
    });
    if (!profiles.some((p) => p.id === state.selectedProfileId)) {
      state.selectedProfileId = profiles[0].id;
    }
    sel.value = state.selectedProfileId;
    sel.disabled = false;

    const active = profiles.find((p) => p.id === state.selectedProfileId) || profiles[0];
    if (!state.plateTextDirty) {
      $("plateSampleText").value = active.plateText || "PGR 2";
    }
    saveBtn.disabled = false;
    status.textContent = `Actual: ${active.plateText || "PGR 2"}`;
    status.className = "badge badge-ok";
    note.textContent = "Se actualiza directo en tu perfil de PGR2 sin tocar progreso ni trofeos (cierra PGR2 antes).";
    renderPlateStyleCallout(active);
    drawPlateCanvasPreview();
  }

  function renderPlateStyleCallout(activeProfile) {
    const box = $("plateStyleCallout");
    const plate = selectedPlate();
    if (!activeProfile || !plate || !state.platesInstalled) {
      box.classList.add("hidden");
      return;
    }
    const usedPlate = state.plates.find((p) => p.id === activeProfile.stylePlateId);
    const usedName = usedPlate ? usedPlate.cityName : "otra ciudad";
    const btn = $("btnUsePlateStyle");
    if (activeProfile.stylePlateId === plate.id) {
      $("plateStyleCalloutText").textContent = `✔ Tu perfil ${activeProfile.name} usa esta placa (${plate.cityName}) en el juego.`;
      btn.classList.add("hidden");
    } else {
      $("plateStyleCalloutText").textContent = `Tu perfil ${activeProfile.name} usa la placa de ${usedName}. Si editas ${plate.cityName}, no la verás en tu coche hasta cambiar el estilo.`;
      btn.classList.toggle("hidden", !plate.iniKey);
    }
    box.classList.remove("hidden");
  }

  async function loadPlates() {
    const res = await api("/api/hub/pgr2/plates");
    state.platesInstalled = Boolean(res.installed);
    state.plates = res.plates || [];
    state.plateProfiles = res.profiles || [];
    state.plateRev += 1;
    if (!state.plates.some((p) => p.id === state.selectedPlateId) && state.plates.length > 0) {
      state.selectedPlateId = state.plates[0].id;
    }
    $("platesMissingNote").classList.toggle("hidden", state.platesInstalled);
    renderPlateList();
    renderSelectedPlateDetails();
    renderProfilePlateControls();
  }

  function handleChosenImageFile(file) {
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      const dataUrl = String(reader.result || "");
      const img = new Image();
      img.onload = () => {
        state.plateImgObj = img;
        const lower = (file.name || "").toLowerCase();
        if (/\.(png|jpe?g|gif)$/.test(lower)) {
          state.plateDataUrl = dataUrl;
        } else {
          const tmp = document.createElement("canvas");
          tmp.width = img.naturalWidth || img.width;
          tmp.height = img.naturalHeight || img.height;
          tmp.getContext("2d").drawImage(img, 0, 0);
          state.plateDataUrl = tmp.toDataURL("image/png");
        }
        $("plateDropHint").textContent = `${file.name} (${img.naturalWidth}×${img.naturalHeight})`;
        drawPlateCanvasPreview();
      };
      img.src = dataUrl;
    };
    reader.readAsDataURL(file);
  }

  $("btnPickPlateImg").addEventListener("click", () => $("plateFileInput").click());
  $("plateDropZone").addEventListener("click", () => $("plateFileInput").click());
  $("plateFileInput").addEventListener("change", (e) => handleChosenImageFile(e.target.files[0]));
  $("plateDropZone").addEventListener("dragover", (e) => {
    e.preventDefault();
    $("plateDropZone").classList.add("dragover");
  });
  $("plateDropZone").addEventListener("dragleave", () => $("plateDropZone").classList.remove("dragover"));
  $("plateDropZone").addEventListener("drop", (e) => {
    e.preventDefault();
    $("plateDropZone").classList.remove("dragover");
    if (e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0]) {
      handleChosenImageFile(e.dataTransfer.files[0]);
    }
  });

  $("plateFitMode").addEventListener("change", drawPlateCanvasPreview);
  $("plateSampleText").addEventListener("input", () => {
    state.plateTextDirty = true;
    drawPlateCanvasPreview();
  });
  $("plateProfileSelect").addEventListener("change", () => {
    state.selectedProfileId = $("plateProfileSelect").value;
    state.plateTextDirty = false;
    renderProfilePlateControls();
  });

  $("btnUsePlateStyle").addEventListener("click", async () => {
    const profileId = $("plateProfileSelect").value || state.selectedProfileId;
    const plate = selectedPlate();
    if (!profileId || !plate) return;
    try {
      setBusy(true);
      const res = await api("/api/hub/pgr2/plates/style", "POST", { profileId, plateId: plate.id });
      playXboxSfx("confirm");
      state.plateProfiles = res.profiles || [];
      renderProfilePlateControls();
      $("progressPhase").textContent = "Estilo de placa cambiado";
      $("progressDetail").textContent = `Tu perfil ahora usa la placa de ${plate.cityName}.`;
    } catch (err) {
      alert(err.message);
    } finally {
      setBusy(false);
    }
  });

  $("btnSavePlateText").addEventListener("click", async () => {
    const profileId = $("plateProfileSelect").value || state.selectedProfileId;
    const plateText = $("plateSampleText").value;
    if (!profileId) {
      return alert("Primero crea un perfil dentro de PGR2.");
    }
    try {
      setBusy(true);
      const res = await api("/api/hub/pgr2/plates/text", "POST", { profileId, plateText });
      playXboxSfx("confirm");
      state.plateProfiles = res.profiles || [];
      state.plateTextDirty = false;
      renderProfilePlateControls();
      $("progressPhase").textContent = "Matrícula guardada";
      $("progressDetail").textContent = `Texto de placa cambiado a "${plateText}" en tu perfil.`;
    } catch (err) {
      alert(err.message);
    } finally {
      setBusy(false);
    }
  });

  $("btnApplyPlate").addEventListener("click", async () => {
    const plate = selectedPlate();
    if (!plate) return;
    if (!state.plateDataUrl) {
      return alert("Elige primero una imagen (.png, .jpg, .webp) para reemplazar esta placa.");
    }
    try {
      setBusy(true);
      await api("/api/hub/pgr2/plates/apply", "POST", {
        plateId: plate.id,
        imageBase64: state.plateDataUrl,
        fitMode: $("plateFitMode").value,
        bgColor: $("plateBgHex").value.trim(),
        textColor: $("plateTextHex").value.trim()
      });
      playXboxSfx("confirm");
      await loadPlates();
      $("progressPhase").textContent = "Placa reemplazada";
      $("progressDetail").textContent = isAdminMode()
        ? `${plate.cityName} actualizada en English_common_resource.xpr y Cities.Ini.`
        : `Placa de ${plate.cityName} actualizada correctamente.`;
    } catch (err) {
      alert(err.message);
    } finally {
      setBusy(false);
    }
  });

  async function restorePlateID(id, label) {
    try {
      setBusy(true);
      await api("/api/hub/pgr2/plates/restore", "POST", { plateId: id });
      playXboxSfx("tab");
      await loadPlates();
      $("progressPhase").textContent = "Placa restaurada";
      $("progressDetail").textContent = isAdminMode()
        ? `Se restauró ${label} desde PCApp\\placa_original\\.`
        : `Se restauró ${label} a su diseño original.`;
    } catch (err) {
      alert(err.message);
    } finally {
      setBusy(false);
    }
  }

  $("btnRestoreOnePlate").addEventListener("click", () => {
    const plate = selectedPlate();
    if (plate) restorePlateID(plate.id, plate.cityName);
  });
  $("btnRestoreAllPlates").addEventListener("click", () => restorePlateID("all", "todas las placas originales"));
  $("btnLaunchFromPlates").addEventListener("click", () => launchGame("pgr2"));

  // Tab 3: Xbox Link (all System Link games)
  function roomGameLabel(gid) {
    if (String(gid || "").toLowerCase() === "gears3") return "Gears of War 3";
    return "PGR2";
  }

  function syncHostGameCopy() {
    const sel = $("hostGameSelect");
    const lbl = $("hostModeLabel");
    const inp = $("hostCityInput");
    if (!sel || !lbl || !inp) return;
    if (sel.value === "gears3") {
      lbl.textContent = "Modo / mapa";
      inp.placeholder = "Ej. Horda / Duelo / Campaña Co-op";
    } else {
      lbl.textContent = "Ciudad / clase";
      inp.placeholder = "Ej. París / Super Car";
    }
  }
  if ($("hostGameSelect")) {
    $("hostGameSelect").addEventListener("change", syncHostGameCopy);
    syncHostGameCopy();
  }
  if ($("onlineFilterGame")) {
    $("onlineFilterGame").addEventListener("change", () => loadRooms());
  }

  async function loadRooms() {
    const srvParam = isAdminMode() ? $("serverUrlInput").value.trim() : "";
    const gameFilter = $("onlineFilterGame") ? $("onlineFilterGame").value : "all";
    const box = $("onlineRoomsList");
    try {
      const qs = new URLSearchParams();
      if (srvParam) qs.set("serverUrl", srvParam);
      if (gameFilter && gameFilter !== "all") qs.set("game", gameFilter);
      const q = qs.toString() ? `?${qs.toString()}` : "";
      const res = await api(`/api/hub/online/rooms${q}`);
      box.innerHTML = "";
      const rooms = res.rooms || [];
      if (rooms.length === 0) {
        box.textContent = "No hay salas System Link activas para este filtro.";
        return;
      }
      rooms.forEach((rm) => {
        const gid = String(rm.gameId || "pgr2").toLowerCase();
        const label = roomGameLabel(gid);
        const row = document.createElement("div");
        row.className = "room-row";
        const info = document.createElement("div");
        const t = document.createElement("div");
        const strong = document.createElement("strong");
        strong.textContent = `[${label}] ${rm.hostName}`;
        t.append(strong, document.createTextNode(` • ${rm.cityOrMode || "System Link"} (${rm.players || "abierta"})`));
        const s = document.createElement("div");
        s.className = "mono muted-small";
        s.textContent = isAdminMode()
          ? `join_ip = ${rm.joinIp} • expira en ${rm.ttlSeconds}s`
          : `IP: ${rm.joinIp} • activa (${rm.ttlSeconds}s)`;
        info.append(t, s);

        const btn = document.createElement("button");
        btn.className = "btn btn-play-sm";
        btn.type = "button";
        btn.textContent = `Unirse y jugar ${label}`;
        btn.addEventListener("click", async () => {
          playXboxSfx("confirm");
          try {
            await api("/api/hub/online/join", "POST", { gameId: gid, joinIp: rm.joinIp, launch: true });
            await refreshState();
          } catch (err) {
            alert(err.message);
          }
        });
        row.append(info, btn);
        box.appendChild(row);
      });
    } catch (err) {
      box.textContent = `Sin conexión con las salas: ${err.message}`;
    }
  }

  $("btnRefreshRooms").addEventListener("click", () => {
    playXboxSfx("nav");
    loadRooms();
  });
  $("btnClearJoin").addEventListener("click", async () => {
    await api("/api/hub/online/clear-join", "POST");
    await refreshState();
  });

  $("btnPublishRoom").addEventListener("click", async () => {
    const payload = {
      serverUrl: isAdminMode() ? $("serverUrlInput").value.trim() : "",
      gameId: $("hostGameSelect") ? $("hostGameSelect").value : "pgr2",
      hostName: $("hostNameInput").value.trim(),
      joinIp: $("hostIpInput").value.trim(),
      cityOrMode: $("hostCityInput").value.trim(),
      players: $("hostPlayersInput").value.trim(),
      heartbeat: false
    };
    try {
      await api("/api/hub/online/publish", "POST", payload);
      playXboxSfx("confirm");
      $("btnCloseRoom").classList.remove("hidden");
      await refreshState();
      await loadRooms();
      if (state.roomBeatTimer) clearInterval(state.roomBeatTimer);
      state.roomBeatTimer = setInterval(() => {
        api("/api/hub/online/publish", "POST", { ...payload, heartbeat: true }).catch(() => {});
      }, 25000);
    } catch (err) {
      alert(err.message);
    }
  });

  $("btnCloseRoom").addEventListener("click", async () => {
    if (state.roomBeatTimer) {
      clearInterval(state.roomBeatTimer);
      state.roomBeatTimer = null;
    }
    await api("/api/hub/online/close", "POST");
    $("btnCloseRoom").classList.add("hidden");
    await loadRooms();
  });

  function syncAdminGameControls() {
    const isHub = $("admGame").value === "gamehub";
    if (isHub) {
      $("admKind").value = "patch";
    }
    $("admKind").disabled = isHub;
    $("btnAdmBaseline").disabled = isHub;
    $("btnAdmExportZip").disabled = isHub;
    $("admIncludeMusic").disabled = isHub;
    $("admVersion").placeholder = isHub ? "ej. 1.3.0 (mayor a la actual)" : "ej. 1.0.0 o 1.1.0";
    $("admNotes").placeholder = isHub
      ? "Ej. Nuevas funciones en Kuribox (si dejas el .zip vacío empaqueta tus .exe locales)"
      : "Ej. Español + Placa + DLC / Base limpia Drive";
  }

  $("admGame").addEventListener("change", syncAdminGameControls);
  syncAdminGameControls();

  // Tab 4: Admin Upload
  $("btnAdmBrowseZip").addEventListener("click", async () => {
    const picked = await api("/api/hub/pick-open-zip", "POST");
    if (picked.path) $("admZipPath").value = picked.path;
  });

  $("btnAdmExportZip").addEventListener("click", async () => {
    if (!isAdminMode()) return;
    try {
      setBusy(true);
      const res = await api("/api/hub/admin/export-base-zip", "POST", {
        gameId: $("admGame").value,
        includeMusic: $("admIncludeMusic").checked
      });
      if (res.cancelled) {
        setBusy(false);
        return;
      }
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  $("btnAdmBaseline").addEventListener("click", async () => {
    if (!isAdminMode()) return;
    try {
      setBusy(true);
      await api("/api/hub/admin/save-baseline", "POST", {
        gameId: $("admGame").value,
        version: $("admVersion").value.trim() || "1.0.0",
        includeMusic: $("admIncludeMusic").checked
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  $("btnAdmUpload").addEventListener("click", async () => {
    if (!isAdminMode()) return;
    try {
      setBusy(true);
      await api("/api/hub/admin/upload", "POST", {
        kind: $("admKind").value,
        gameId: $("admGame").value,
        serverUrl: $("serverUrlInput").value.trim(),
        adminPassword: $("admPass").value,
        version: $("admVersion").value.trim() || "1.0.0",
        notes: $("admNotes").value.trim(),
        externalUrl: $("admExternalUrl").value.trim(),
        zipPath: $("admZipPath").value.trim(),
        includeMusic: $("admIncludeMusic").checked
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  $("btnAdmOpenWeb").addEventListener("click", async () => {
    if (!isAdminMode()) return;
    const u = $("serverUrlInput").value.trim();
    if (!u) return alert("Escribe primero la URL de tu servidor.");
    await api("/api/hub/open-target", "POST", { target: u });
  });

  $("btnQuit").addEventListener("click", async () => {
    await api("/api/app/quit", "POST").catch(() => {});
    window.close();
  });

  setInterval(() => {
    fetch("/api/app/heartbeat", { method: "POST" }).catch(() => {});
  }, 2000);

  updateSoundButton();
  startXboxIntro(false);
  refreshState().catch((err) => {
    $("progressPhase").textContent = "Error al inicializar";
    $("progressDetail").textContent = err.message;
  });
})();
