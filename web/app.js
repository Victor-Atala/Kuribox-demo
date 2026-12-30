(() => {
  const $ = (id) => document.getElementById(id);

  if (window.location.protocol === "file:") {
    $("fileProtoAlert").classList.remove("hidden");
    return;
  }

  const state = {
    info: null,
    pollTimer: null,
    roomBeatTimer: null,
    lastMode: "",
    lastLaunchDir: "",
    lastOpenDir: ""
  };

  function formatBytes(bytes) {
    if (!bytes || bytes <= 0) return "0 MB";
    const gb = bytes / (1024 * 1024 * 1024);
    if (gb >= 1) return `${gb.toFixed(2)} GB`;
    const mb = bytes / (1024 * 1024);
    if (mb >= 1) return `${mb.toFixed(1)} MB`;
    return `${(bytes / 1024).toFixed(1)} KB`;
  }

  function currentOptions() {
    return {
      resetProgress: $("optResetProgress").checked,
      includeMusic: state.info && state.info.spec.supportsMusicOpt ? $("optIncludeMusic").checked : false,
      createShortcuts: $("optCreateShortcuts").checked
    };
  }

  async function apiJSON(url, method = "GET", body = null) {
    const opts = { method, headers: {} };
    if (body !== null) {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body);
    }
    const res = await fetch(url, opts);
    const data = await res.json().catch(() => ({}));
    if (!res.ok) {
      throw new Error(data.error || `Error HTTP ${res.status}`);
    }
    return data;
  }

  function setBusy(busy) {
    [
      "optResetProgress",
      "optIncludeMusic",
      "optCreateShortcuts",
      "btnBrowseZip",
      "btnExportZip",
      "btnBrowseInstall",
      "btnInstallDir",
      "btnCleanHere",
      "btnSaveBaseline",
      "btnCreateDeltaZip",
      "btnUploadPatch",
      "btnApplyRemote",
      "btnApplyManualPatch"
    ].forEach((id) => {
      const el = $(id);
      if (el) el.disabled = busy;
    });
  }

  function updateCleanHereWarning() {
    const warn = $("cleanHereWarn");
    if (!state.info) return;
    if (state.info.hasSaves && $("optResetProgress").checked) {
      warn.classList.remove("hidden");
    } else {
      warn.classList.add("hidden");
    }
  }

  document.querySelectorAll(".tab").forEach((btn) => {
    btn.addEventListener("click", () => {
      document.querySelectorAll(".tab").forEach((b) => b.classList.remove("active"));
      btn.classList.add("active");
      const target = btn.dataset.tab;
      $("tab-install").classList.toggle("hidden", target !== "install");
      $("tab-updates").classList.toggle("hidden", target !== "updates");
      $("tab-online").classList.toggle("hidden", target !== "online");
    });
  });

  async function refreshInfo() {
    const opts = currentOptions();
    const qs = new URLSearchParams({
      resetProgress: String(opts.resetProgress),
      includeMusic: String(opts.includeMusic),
      createShortcuts: String(opts.createShortcuts)
    });
    const firstLoad = !state.info;
    const data = await apiJSON(`/api/info?${qs.toString()}`);
    state.info = data;

    document.title = `Instalador Rápido — ${data.spec.title}`;
    $("gameTitle").textContent = data.spec.title;
    $("baseDirText").textContent = data.baseDir;
    $("planEstimate").textContent = `${data.planFiles} archivos • ${formatBytes(data.planBytes)}`;

    const ver = (data.serverConfig && data.serverConfig.installedVersion) || data.manifestVersion || "";
    $("versionBadge").textContent = ver ? `v${ver}` : "v—";

    const savesBadge = $("savesBadge");
    if (data.hasSaves) {
      savesBadge.textContent = "Con partidas aquí (intactas)";
      savesBadge.className = "badge badge-warn";
    } else {
      savesBadge.textContent = "Sin partidas aquí (limpio)";
      savesBadge.className = "badge badge-ok";
    }

    $("optMusicRow").classList.toggle("hidden", !data.spec.supportsMusicOpt);
    $("tabOnlineBtn").classList.toggle("hidden", data.spec.id !== "pgr2");

    const vcBadge = $("vcBadge");
    const vcAlert = $("vcAlert");
    if (data.spec.needsVCRedist) {
      vcBadge.classList.remove("hidden");
      if (data.hasVCRedist) {
        vcBadge.textContent = "VC++ x64 OK";
        vcBadge.className = "badge badge-ok";
        vcAlert.classList.add("hidden");
      } else {
        vcBadge.textContent = "Falta VC++ x64";
        vcBadge.className = "badge badge-danger";
        vcAlert.classList.remove("hidden");
      }
    } else {
      vcBadge.classList.add("hidden");
      vcAlert.classList.add("hidden");
    }

    if (data.hasManifest) {
      $("manifestStatusBox").textContent = `Punto base activo: v${data.manifestVersion || "1.0.0"} (${data.manifestFiles} archivos rastreados, sin partidas)`;
    } else {
      $("manifestStatusBox").textContent = "Sin punto base guardado todavía. Pulsa '1. Guardar punto base' antes de generar parches.";
    }

    if (data.spec.id === "pgr2") {
      $("currentJoinBox").textContent = data.joinIp
        ? `join_ip actual: '${data.joinIp}'`
        : "join_ip actual: (vacío — modo normal / anfitrión)";
      const hints = (data.ipHints || []).join(" • ");
      $("ipHintsBox").textContent = hints ? `IPs detectadas aquí: ${hints}` : "Escribe tu IP de Tailscale / ZeroTier / Radmin VPN.";
    }

    if (firstLoad) {
      $("zipPathInput").value = data.defaultZipPath || "";
      $("installDirInput").value = data.spec.defaultInstallDir || "";
      $("serverUrlInput").value = (data.serverConfig && data.serverConfig.serverUrl) || "";
      $("hostNameInput").value = (data.serverConfig && data.serverConfig.hostName) || "";
    }

    updateCleanHereWarning();
  }

  function renderProgress(snap) {
    const fill = $("progressFill");
    fill.classList.remove("done", "error");

    let pct = 0;
    if (snap.totalBytes > 0) {
      pct = Math.min(100, Math.round((snap.doneBytes / snap.totalBytes) * 100));
    } else if (snap.totalFiles > 0) {
      pct = Math.min(100, Math.round((snap.doneFiles / snap.totalFiles) * 100));
    } else if (!snap.running && snap.resultMsg) {
      pct = 100;
    }

    fill.style.width = `${pct}%`;
    $("progressPhase").textContent = snap.phase || "Listo";
    $("progressStats").textContent = `${pct}% • ${snap.doneFiles}/${snap.totalFiles} • ${formatBytes(snap.doneBytes)} / ${formatBytes(snap.totalBytes)}`;

    if (snap.running) {
      $("progressDetail").textContent = snap.currentFile ? `Procesando: ${snap.currentFile}` : "Trabajando...";
      $("progressMessage").textContent = "";
      $("btnOpenDest").classList.add("hidden");
      $("btnLaunchGame").classList.add("hidden");
      setBusy(true);
      return;
    }

    setBusy(false);

    if (snap.errorMsg) {
      fill.classList.add("error");
      $("progressPhase").textContent = "Error durante el proceso";
      $("progressDetail").textContent = snap.errorMsg;
      $("progressMessage").textContent = "";
      return;
    }

    if (snap.resultMsg) {
      fill.style.width = "100%";
      fill.classList.add("done");
      $("progressPhase").textContent = "Proceso completado";
      $("progressDetail").textContent = snap.outputPath || "";
      $("progressMessage").textContent = snap.resultMsg;

      if (state.lastOpenDir) {
        $("btnOpenDest").classList.remove("hidden");
      }
      if ((state.lastMode === "install" || state.lastMode === "clean" || state.lastMode === "patch") && state.lastLaunchDir) {
        $("btnLaunchGame").classList.remove("hidden");
      }
      refreshInfo().catch(() => {});
    }
  }

  function startPolling() {
    if (state.pollTimer) clearInterval(state.pollTimer);
    const tick = async () => {
      try {
        const snap = await apiJSON("/api/progress");
        renderProgress(snap);
        if (!snap.running && state.pollTimer) {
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

  $("optResetProgress").addEventListener("change", () => {
    updateCleanHereWarning();
    refreshInfo().catch(console.error);
  });
  $("optIncludeMusic").addEventListener("change", () => refreshInfo().catch(console.error));
  $("optCreateShortcuts").addEventListener("change", () => refreshInfo().catch(console.error));
  $("btnOpenVCRedist").addEventListener("click", () => apiJSON("/api/open-vcredist", "POST"));

  $("btnBrowseZip").addEventListener("click", async () => {
    const res = await apiJSON("/api/pick-zip", "POST");
    if (res.path) $("zipPathInput").value = res.path;
  });

  $("btnBrowseInstall").addEventListener("click", async () => {
    const res = await apiJSON("/api/pick-folder", "POST");
    if (res.path) $("installDirInput").value = res.path;
  });

  $("btnExportZip").addEventListener("click", async () => {
    let zipPath = $("zipPathInput").value.trim();
    if (!zipPath) {
      const picked = await apiJSON("/api/pick-zip", "POST");
      if (!picked.path) return;
      zipPath = picked.path;
      $("zipPathInput").value = zipPath;
    }
    state.lastMode = "zip";
    state.lastOpenDir = zipPath;
    state.lastLaunchDir = "";
    try {
      setBusy(true);
      await apiJSON("/api/export-zip", "POST", { zipPath, options: currentOptions() });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  $("btnInstallDir").addEventListener("click", async () => {
    let dstDir = $("installDirInput").value.trim();
    if (!dstDir) {
      const picked = await apiJSON("/api/pick-folder", "POST");
      if (!picked.path) return;
      dstDir = picked.path;
      $("installDirInput").value = dstDir;
    }
    state.lastMode = "install";
    state.lastOpenDir = dstDir;
    state.lastLaunchDir = dstDir;
    try {
      setBusy(true);
      await apiJSON("/api/install", "POST", { dstDir, options: currentOptions() });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  $("btnCleanHere").addEventListener("click", async () => {
    const opts = currentOptions();
    if (state.info && state.info.hasSaves && opts.resetProgress) {
      const ok = window.confirm(
        "Esta carpeta tiene partidas guardadas.\n\n" +
        "Si continúas, se borrarán las partidas de ESTA carpeta para dejarla desde 0.\n" +
        "¿Seguro que quieres reiniciar esta carpeta desde 0?"
      );
      if (!ok) return;
    }
    state.lastMode = "clean";
    state.lastOpenDir = state.info ? state.info.baseDir : "";
    state.lastLaunchDir = state.info ? state.info.baseDir : "";
    try {
      setBusy(true);
      await apiJSON("/api/clean-here", "POST", { options: opts });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  // Tab 2: Server URL & Updates
  $("btnSaveServerUrl").addEventListener("click", async () => {
    try {
      const res = await apiJSON("/api/server-config", "POST", {
        serverUrl: $("serverUrlInput").value.trim(),
        hostName: $("hostNameInput").value.trim()
      });
      $("serverUrlInput").value = res.serverUrl || "";
      await refreshInfo();
      $("remoteStatusBox").textContent = `URL guardada: ${res.serverUrl || "(vacía)"}`;
    } catch (err) {
      alert(err.message);
    }
  });

  $("btnOpenAdminWeb").addEventListener("click", async () => {
    const u = $("serverUrlInput").value.trim();
    if (!u) {
      alert("Escribe y guarda primero la URL de tu MiniServer.");
      return;
    }
    await apiJSON("/api/open-folder", "POST", { path: u });
  });

  $("btnCheckUpdate").addEventListener("click", async () => {
    try {
      const u = $("serverUrlInput").value.trim();
      const res = await apiJSON(`/api/update/check?serverUrl=${encodeURIComponent(u)}`);
      if (!res.latest) {
        $("remoteStatusBox").textContent = "Conectado. No hay parches publicados todavía para este juego.";
        return;
      }
      const inst = res.installedVersion || "sin registrar";
      const lat = res.latest;
      $("remoteStatusBox").textContent = `Instalada: v${inst} • Disponible: v${lat.version} (${lat.fileCount} archivos, ${formatBytes(lat.sizeBytes)}) — ${lat.notes || ""}`;
    } catch (err) {
      $("remoteStatusBox").textContent = `Error: ${err.message}`;
    }
  });

  $("btnApplyRemote").addEventListener("click", async () => {
    state.lastMode = "patch";
    state.lastOpenDir = state.info ? state.info.baseDir : "";
    state.lastLaunchDir = state.info ? state.info.baseDir : "";
    try {
      setBusy(true);
      await apiJSON("/api/update/apply-remote", "POST", {
        serverUrl: $("serverUrlInput").value.trim(),
        createShortcuts: $("optCreateShortcuts").checked
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  $("btnBrowseManualPatch").addEventListener("click", async () => {
    const res = await apiJSON("/api/patch/pick-open-zip", "POST");
    if (res.path) $("manualPatchPath").value = res.path;
  });

  $("btnApplyManualPatch").addEventListener("click", async () => {
    let zp = $("manualPatchPath").value.trim();
    if (!zp) {
      const picked = await apiJSON("/api/patch/pick-open-zip", "POST");
      if (!picked.path) return;
      zp = picked.path;
      $("manualPatchPath").value = zp;
    }
    state.lastMode = "patch";
    state.lastOpenDir = state.info ? state.info.baseDir : "";
    state.lastLaunchDir = state.info ? state.info.baseDir : "";
    try {
      setBusy(true);
      await apiJSON("/api/patch/apply-local", "POST", {
        zipPath: zp,
        createShortcuts: $("optCreateShortcuts").checked
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  $("btnSaveBaseline").addEventListener("click", async () => {
    state.lastMode = "";
    state.lastOpenDir = "";
    state.lastLaunchDir = "";
    try {
      setBusy(true);
      await apiJSON("/api/patch/save-baseline", "POST", {
        version: $("baselineVerInput").value.trim() || "1.0.0",
        includeMusic: $("optIncludeMusic").checked
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  $("btnCreateDeltaZip").addEventListener("click", async () => {
    const ver = $("deltaVerInput").value.trim();
    if (!ver) {
      alert("Escribe el número de versión (ej. 1.1.0).");
      return;
    }
    const picked = await apiJSON("/api/pick-zip", "POST");
    if (!picked.path) return;
    state.lastMode = "";
    state.lastOpenDir = picked.path;
    state.lastLaunchDir = "";
    try {
      setBusy(true);
      await apiJSON("/api/patch/create-delta", "POST", {
        version: ver,
        notes: $("deltaNotesInput").value.trim(),
        zipPath: picked.path,
        includeMusic: $("optIncludeMusic").checked,
        updateBaseline: true
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  $("btnUploadPatch").addEventListener("click", async () => {
    const ver = $("deltaVerInput").value.trim();
    if (!ver) {
      alert("Escribe el número de versión (ej. 1.1.0).");
      return;
    }
    state.lastMode = "";
    state.lastOpenDir = "";
    state.lastLaunchDir = "";
    try {
      setBusy(true);
      await apiJSON("/api/patch/upload", "POST", {
        serverUrl: $("serverUrlInput").value.trim(),
        adminPassword: $("adminPassInput").value,
        version: ver,
        notes: $("deltaNotesInput").value.trim(),
        includeMusic: $("optIncludeMusic").checked
      });
      startPolling();
    } catch (err) {
      setBusy(false);
      alert(err.message);
    }
  });

  // Tab 3: Online System Link
  async function loadRooms() {
    const u = $("serverUrlInput").value.trim();
    const box = $("onlineRoomsList");
    try {
      const res = await apiJSON(`/api/online/rooms?serverUrl=${encodeURIComponent(u)}`);
      box.innerHTML = "";
      const rooms = res.rooms || [];
      if (rooms.length === 0) {
        box.textContent = "No hay salas activas ahora.";
        return;
      }
      rooms.forEach((rm) => {
        const row = document.createElement("div");
        row.className = "room-row";
        const info = document.createElement("div");
        const t = document.createElement("div");
        const strong = document.createElement("strong");
        strong.textContent = rm.hostName;
        t.append(strong, document.createTextNode(` • ${rm.cityOrMode || "PGR2"} (${rm.players || "abierta"})`));
        const s = document.createElement("div");
        s.className = "mono muted-small";
        s.textContent = `join_ip = ${rm.joinIp} • expira en ${rm.ttlSeconds}s`;
        info.append(t, s);

        const btn = document.createElement("button");
        btn.className = "btn btn-primary";
        btn.type = "button";
        btn.textContent = "Unirse y abrir";
        btn.addEventListener("click", async () => {
          await apiJSON("/api/online/join", "POST", { joinIp: rm.joinIp, launch: true });
          await refreshInfo();
        });
        row.append(info, btn);
        box.appendChild(row);
      });
    } catch (err) {
      box.textContent = `Error: ${err.message}`;
    }
  }

  $("btnRefreshRooms").addEventListener("click", loadRooms);

  $("btnClearJoinIP").addEventListener("click", async () => {
    await apiJSON("/api/online/clear-join", "POST");
    await refreshInfo();
  });

  $("btnPublishRoom").addEventListener("click", async () => {
    const payload = {
      serverUrl: $("serverUrlInput").value.trim(),
      hostName: $("hostNameInput").value.trim(),
      joinIp: $("hostIpInput").value.trim(),
      cityOrMode: $("hostCityInput").value.trim(),
      players: $("hostPlayersInput").value.trim(),
      heartbeat: false
    };
    try {
      await apiJSON("/api/online/publish", "POST", payload);
      $("btnCloseRoom").classList.remove("hidden");
      await refreshInfo();
      await loadRooms();
      if (state.roomBeatTimer) clearInterval(state.roomBeatTimer);
      state.roomBeatTimer = setInterval(() => {
        apiJSON("/api/online/publish", "POST", { ...payload, heartbeat: true }).catch(() => {});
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
    await apiJSON("/api/online/close", "POST");
    $("btnCloseRoom").classList.add("hidden");
    await loadRooms();
  });

  $("btnOpenDest").addEventListener("click", async () => {
    if (!state.lastOpenDir) return;
    await apiJSON("/api/open-folder", "POST", { path: state.lastOpenDir });
  });

  $("btnLaunchGame").addEventListener("click", async () => {
    if (!state.lastLaunchDir) return;
    try {
      await apiJSON("/api/launch", "POST", { dir: state.lastLaunchDir });
    } catch (err) {
      alert(err.message);
    }
  });

  $("btnQuit").addEventListener("click", async () => {
    await apiJSON("/api/app/quit", "POST").catch(() => {});
    window.close();
  });

  setInterval(() => {
    fetch("/api/app/heartbeat", { method: "POST" }).catch(() => {});
  }, 2000);

  refreshInfo().catch((err) => {
    $("progressPhase").textContent = "Error al inicializar";
    $("progressDetail").textContent = err.message;
  });
})();
