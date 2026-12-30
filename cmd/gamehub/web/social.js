(() => {
  const $ = (id) => document.getElementById(id);

  const GAME_LABELS = {
    pgr2: "Project Gotham Racing 2",
    hulk: "Hulk: Ultimate Destruction",
    skylanders: "Skylanders: Giants",
    gears3: "Gears of War 3",
  };

  let profileState = { loggedIn: false, serverUrl: "", autoSync: true, user: null };
  let socialSnap = null;
  let authMode = "login";
  let pendingInvite = null;
  let pollTimer = null;

  function absAvatar(url) {
    if (!url) return "";
    if (/^https?:\/\//i.test(url) || url.startsWith("data:")) return url;
    const base = (profileState.serverUrl || "").replace(/\/+$/, "");
    return base ? base + url : "";
  }

  function initials(name) {
    const s = (name || "?").trim();
    return s ? s.slice(0, 2).toUpperCase() : "?";
  }

  function renderAvatar(el, url, name) {
    if (!el) return;
    const full = absAvatar(url);
    if (full) {
      el.innerHTML = `<img src="${full}" alt="">`;
    } else {
      el.textContent = initials(name);
    }
  }

  async function api(path, opts = {}) {
    const res = await fetch(path, {
      headers: { "Content-Type": "application/json" },
      ...opts,
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || `Error ${res.status}`);
    return data;
  }

  function showProfileMsg(text, isErr = false) {
    const el = $("profileMsg");
    if (!el) return;
    if (!text) {
      el.classList.add("hidden");
      return;
    }
    el.textContent = text;
    el.classList.toggle("err", isErr);
    el.classList.remove("hidden");
  }

  function gameLabel(id) {
    return GAME_LABELS[id] || id || "Juego";
  }

  function updateTopbar() {
    const user = profileState.user;
    const nameEl = $("topbarProfileName");
    const dotEl = $("topbarProfileDot");
    const avEl = $("topbarProfileAvatar");
    if (profileState.loggedIn && user) {
      nameEl.textContent = user.displayName || user.username;
      dotEl.className = "status-dot online";
      renderAvatar(avEl, user.avatarUrl, user.displayName || user.username);
    } else {
      nameEl.textContent = "Perfil";
      dotEl.className = "status-dot";
      avEl.textContent = "GH";
    }
    const badge = $("friendsBadge");
    const pendingCount = socialSnap
      ? (socialSnap.incomingRequests || []).length + (socialSnap.invites || []).length
      : 0;
    if (pendingCount > 0) {
      badge.textContent = String(pendingCount);
      badge.classList.remove("hidden");
    } else {
      badge.classList.add("hidden");
    }
  }

  function renderProfileModal() {
    const logged = profileState.loggedIn && profileState.user;
    $("profileAuthView").classList.toggle("hidden", !!logged);
    $("profileSignedView").classList.toggle("hidden", !logged);

    if (!logged) {
      $("btnAuthTabLogin").classList.toggle("active", authMode === "login");
      $("btnAuthTabRegister").classList.toggle("active", authMode === "register");
      $("authEmailGroup").classList.toggle("hidden", authMode !== "register");
      $("authDisplayGroup").classList.toggle("hidden", authMode !== "register");
      $("authIdentLabel").textContent = authMode === "login" ? "Usuario o correo" : "Nombre de usuario";
      $("btnAuthSubmit").textContent = authMode === "login" ? "Iniciar sesión" : "Crear perfil en la nube";
      return;
    }

    const u = profileState.user;
    renderAvatar($("profileModalAvatar"), u.avatarUrl, u.displayName || u.username);
    $("profileModalDisplay").textContent = u.displayName || u.username;
    $("profileModalUser").textContent = `@${u.username}` + (u.email ? ` • ${u.email}` : "");
    $("profileDisplayNameInput").value = u.displayName || "";
    $("profileAutoSyncCheck").checked = profileState.autoSync !== false;

    const savesBox = $("profileSavesGrid");
    savesBox.innerHTML = "";
    const saves = u.saves || {};
    Object.keys(GAME_LABELS).forEach((gid) => {
      const meta = saves[gid];
      const item = document.createElement("div");
      item.className = "profile-save-item";
      const infoText = meta
        ? `${meta.fileCount} arch. • ${(meta.sizeBytes / 1024).toFixed(1)} KB`
        : "Sin respaldo en la nube";
      item.innerHTML = `
        <div class="profile-save-head">
          <span>${gameLabel(gid)}</span>
        </div>
        <span class="muted-small">${infoText}</span>
        <div class="input-row" style="gap:4px">
          <button class="btn btn-secondary btn-sm" data-sync-up="${gid}" type="button">Subir</button>
          <button class="btn btn-ghost btn-sm" data-sync-down="${gid}" type="button" ${meta ? "" : "disabled"}>Bajar</button>
        </div>
      `;
      savesBox.appendChild(item);
    });

    savesBox.querySelectorAll("[data-sync-up]").forEach((btn) => {
      btn.addEventListener("click", () => syncSaveManual(btn.dataset.syncUp, "upload"));
    });
    savesBox.querySelectorAll("[data-sync-down]").forEach((btn) => {
      btn.addEventListener("click", () => syncSaveManual(btn.dataset.syncDown, "download"));
    });
  }

  async function syncSaveManual(gameId, direction) {
    showProfileMsg(direction === "upload" ? `Subiendo partida de ${gameLabel(gameId)}...` : `Descargando partida de ${gameLabel(gameId)}...`);
    try {
      await api("/api/hub/profile/sync-save", {
        method: "POST",
        body: JSON.stringify({ gameId, direction }),
      });
      await loadProfile(true);
      showProfileMsg(direction === "upload" ? `Partida de ${gameLabel(gameId)} subida a la nube.` : `Partida de ${gameLabel(gameId)} descargada.`);
    } catch (err) {
      showProfileMsg(err.message, true);
    }
  }

  function resizeImageToDataUrl(dataUrl) {
    return new Promise((resolve, reject) => {
      const img = new Image();
      img.onload = () => {
        const size = 256;
        const canvas = document.createElement("canvas");
        canvas.width = size;
        canvas.height = size;
        const ctx = canvas.getContext("2d");
        const side = Math.min(img.width, img.height);
        const sx = (img.width - side) / 2;
        const sy = (img.height - side) / 2;
        ctx.drawImage(img, sx, sy, side, side, 0, 0, size, size);
        resolve(canvas.toDataURL("image/jpeg", 0.88));
      };
      img.onerror = () => reject(new Error("No se pudo procesar la imagen."));
      img.src = dataUrl;
    });
  }

  function renderFriendsOverlay() {
    const logged = profileState.loggedIn && profileState.user;
    $("friendsGuestBox").classList.toggle("hidden", !!logged);
    $("friendsMainBox").classList.toggle("hidden", !logged);
    if (!logged) return;

    const u = (socialSnap && socialSnap.me) || profileState.user;
    renderAvatar($("friendsMeAvatar"), u.avatarUrl, u.displayName || u.username);
    $("friendsMeName").textContent = u.displayName || u.username;
    $("friendsMeUser").textContent = `@${u.username}`;

    const reqWrap = $("friendsRequestsWrap");
    const reqList = $("friendsRequestsList");
    const incoming = (socialSnap && socialSnap.incomingRequests) || [];
    reqWrap.classList.toggle("hidden", incoming.length === 0);
    reqList.innerHTML = "";
    incoming.forEach((p) => {
      const row = document.createElement("div");
      row.className = "friend-row";
      row.innerHTML = `
        <div class="friend-row-info">
          <div class="avatar-circle avatar-md"></div>
          <div class="friend-text">
            <span class="friend-name">${escapeHtml(p.displayName || p.username)}</span>
            <span class="friend-sub">@${escapeHtml(p.username)}</span>
          </div>
        </div>
        <div class="friend-actions">
          <button class="btn btn-primary btn-sm" data-acc="${p.id}" type="button">✓</button>
          <button class="btn btn-ghost btn-sm" data-dec="${p.id}" type="button">×</button>
        </div>
      `;
      renderAvatar(row.querySelector(".avatar-circle"), p.avatarUrl, p.displayName || p.username);
      reqList.appendChild(row);
    });
    reqList.querySelectorAll("[data-acc]").forEach((b) =>
      b.addEventListener("click", () => respondFriend(b.dataset.acc, true))
    );
    reqList.querySelectorAll("[data-dec]").forEach((b) =>
      b.addEventListener("click", () => respondFriend(b.dataset.dec, false))
    );

    const fList = $("friendsList");
    const friends = (socialSnap && socialSnap.friends) || [];
    fList.innerHTML = "";
    if (friends.length === 0) {
      fList.innerHTML = `<p class="muted-small">Aún no tienes amigos. Agrégalos arriba por usuario o correo.</p>`;
      return;
    }
    const selGame = $("friendsInviteGame")?.value || "pgr2";
    friends.forEach((f) => {
      const subText =
        f.roomCode
          ? `Gears of War 3 • ${f.roomCode}`
          : f.status === "in-game"
          ? `Jugando ${gameLabel(f.gameId)}`
          : f.status === "online"
          ? "En línea"
          : "Desconectado";
      const joinBtnHtml = f.roomCode
        ? `<button class="btn btn-primary btn-sm" data-join-g3="${escapeHtml(f.id)}" data-room="${escapeHtml(f.roomCode)}" type="button">Unirse</button>`
        : "";
      const row = document.createElement("div");
      row.className = "friend-row";
      row.innerHTML = `
        <div class="friend-row-info">
          <div class="avatar-circle avatar-md"></div>
          <div class="friend-text">
            <span class="friend-name"><span class="status-dot ${f.status}"></span> ${escapeHtml(f.displayName || f.username)}</span>
            <span class="friend-sub ${f.status}">${escapeHtml(subText)}</span>
          </div>
        </div>
        <div class="friend-actions">
          ${joinBtnHtml}
          <button class="btn btn-secondary btn-sm" data-invite="${f.id}" data-game="${selGame}" type="button">Invitar</button>
        </div>
      `;
      renderAvatar(row.querySelector(".avatar-circle"), f.avatarUrl, f.displayName || f.username);
      fList.appendChild(row);
    });
    fList.querySelectorAll("[data-join-g3]").forEach((b) =>
      b.addEventListener("click", () => joinGears3Friend(b.dataset.joinG3, b.dataset.room))
    );
    fList.querySelectorAll("[data-invite]").forEach((b) =>
      b.addEventListener("click", () => sendInvite(b.dataset.invite))
    );
  }

  function escapeHtml(s) {
    return String(s || "").replace(/[&<>"']/g, (c) => ({
      "&": "&amp;",
      "<": "&lt;",
      ">": "&gt;",
      '"': "&quot;",
      "'": "&#39;",
    }[c]));
  }

  function renderInviteToast() {
    const invites = (socialSnap && socialSnap.invites) || [];
    const toast = $("inviteToast");
    if (invites.length === 0) {
      pendingInvite = null;
      toast.classList.add("hidden");
      return;
    }
    pendingInvite = invites[0];
    renderAvatar($("inviteToastAvatar"), pendingInvite.fromAvatarUrl, pendingInvite.fromName);
    $("inviteToastTitle").textContent = `${pendingInvite.fromName} te invitó`;
    const extra = pendingInvite.roomCode || pendingInvite.joinIp || "";
    $("inviteToastSub").textContent = gameLabel(pendingInvite.gameId) + (extra ? ` • ${extra}` : "");
    toast.classList.remove("hidden");
  }

  async function loadProfile(refresh = false) {
    try {
      const data = await api("/api/hub/profile" + (refresh ? "?refresh=1" : ""));
      profileState = data;
      updateTopbar();
      renderProfileModal();
      renderFriendsOverlay();
    } catch (_) {}
  }

  async function loadSocial() {
    if (!profileState.loggedIn) return;
    try {
      const data = await api("/api/hub/social");
      if (data.loggedIn && data.snapshot) {
        profileState.serverUrl = data.serverUrl || profileState.serverUrl;
        profileState.user = data.snapshot.me;
        socialSnap = data.snapshot;
        updateTopbar();
        renderFriendsOverlay();
        renderInviteToast();
      }
    } catch (_) {}
  }

  async function respondFriend(fromId, accept) {
    try {
      await api("/api/hub/social/friends/respond", {
        method: "POST",
        body: JSON.stringify({ fromId, accept }),
      });
      await loadSocial();
    } catch (err) {
      $("friendsStatus").textContent = err.message;
    }
  }

  async function joinGears3Friend(friendId, roomCode) {
    $("friendsStatus").textContent = `Uniéndose a ${roomCode || "sala"}...`;
    try {
      await api("/api/hub/social/join-gears3", {
        method: "POST",
        body: JSON.stringify({ friendId, roomCode }),
      });
      $("friendsStatus").textContent = "Abriendo Gears of War 3 directo en la sala...";
      $("friendsOverlay").classList.add("hidden");
    } catch (err) {
      $("friendsStatus").textContent = err.message;
    }
  }

  async function sendInvite(toId) {
    const gameId = $("friendsInviteGame").value || "pgr2";
    const joinIp = ($("hostIpInput")?.value || "").trim();
    $("friendsStatus").textContent = "Enviando invitación...";
    try {
      await api("/api/hub/social/invite", {
        method: "POST",
        body: JSON.stringify({ toId, gameId, joinIp, note: "Invitación desde Kuribox" }),
      });
      $("friendsStatus").textContent = `Invitación enviada (${gameLabel(gameId)}).`;
    } catch (err) {
      $("friendsStatus").textContent = err.message;
    }
  }

  function openProfileModal() {
    showProfileMsg("");
    $("profileModal").classList.remove("hidden");
    loadProfile(true);
  }

  function closeProfileModal() {
    $("profileModal").classList.add("hidden");
  }

  function openFriendsOverlay() {
    $("friendsOverlay").classList.remove("hidden");
    renderFriendsOverlay();
    loadSocial();
  }

  function toggleFriendsOverlay() {
    if ($("friendsOverlay").classList.contains("hidden")) {
      openFriendsOverlay();
    } else {
      $("friendsOverlay").classList.add("hidden");
    }
  }

  window.GameHubSocial = {
    openFriendsOverlay,
    openProfileModal,
    refresh: loadSocial,
  };

  // Wire UI Events
  $("btnTopbarProfile").addEventListener("click", openProfileModal);
  $("btnCloseProfileModal").addEventListener("click", closeProfileModal);
  $("btnTopbarFriends").addEventListener("click", toggleFriendsOverlay);
  $("btnCloseFriends").addEventListener("click", () => $("friendsOverlay").classList.add("hidden"));
  $("btnFriendsOpenLogin").addEventListener("click", () => {
    $("friendsOverlay").classList.add("hidden");
    openProfileModal();
  });

  $("btnAuthTabLogin").addEventListener("click", () => {
    authMode = "login";
    showProfileMsg("");
    renderProfileModal();
  });
  $("btnAuthTabRegister").addEventListener("click", () => {
    authMode = "register";
    showProfileMsg("");
    renderProfileModal();
  });

  $("profileAuthForm").addEventListener("submit", async (e) => {
    e.preventDefault();
    const ident = $("authIdentInput").value.trim();
    const email = $("authEmailInput").value.trim();
    const pass = $("authPassInput").value;
    const displayName = $("authDisplayInput").value.trim();
    showProfileMsg(authMode === "login" ? "Iniciando sesión..." : "Creando cuenta...");
    try {
      if (authMode === "login") {
        await api("/api/hub/profile/login", {
          method: "POST",
          body: JSON.stringify({ identifier: ident, password: pass }),
        });
      } else {
        await api("/api/hub/profile/register", {
          method: "POST",
          body: JSON.stringify({ username: ident, email, password: pass, displayName }),
        });
      }
      $("authPassInput").value = "";
      await loadProfile(true);
      await loadSocial();
      showProfileMsg(authMode === "login" ? "Sesión iniciada correctamente." : "Perfil creado. Tus partidas se están sincronizando.");
    } catch (err) {
      showProfileMsg(err.message, true);
    }
  });

  $("btnProfilePickAvatar").addEventListener("click", async () => {
    showProfileMsg("");
    try {
      const picked = await api("/api/hub/profile/pick-avatar", { method: "POST" });
      if (picked.cancelled) return;
      showProfileMsg("Subiendo imagen de perfil...");
      const resized = await resizeImageToDataUrl(picked.dataUrl);
      await api("/api/hub/profile/avatar", {
        method: "POST",
        body: JSON.stringify({ dataUrl: resized }),
      });
      await loadProfile(true);
      showProfileMsg("Imagen de perfil actualizada.");
    } catch (err) {
      showProfileMsg(err.message, true);
    }
  });

  $("btnProfileSaveName").addEventListener("click", async () => {
    try {
      await api("/api/hub/profile/update", {
        method: "POST",
        body: JSON.stringify({ displayName: $("profileDisplayNameInput").value.trim() }),
      });
      await loadProfile(true);
      showProfileMsg("Nombre actualizado.");
    } catch (err) {
      showProfileMsg(err.message, true);
    }
  });

  $("profileAutoSyncCheck").addEventListener("change", async (e) => {
    try {
      await api("/api/hub/profile/toggle-sync", {
        method: "POST",
        body: JSON.stringify({ autoSync: e.target.checked }),
      });
      profileState.autoSync = e.target.checked;
    } catch (_) {}
  });

  $("btnProfileLogout").addEventListener("click", async () => {
    await api("/api/hub/profile/logout", { method: "POST" }).catch(() => {});
    socialSnap = null;
    await loadProfile(false);
    showProfileMsg("Sesión cerrada.");
  });

  $("btnAddFriend").addEventListener("click", async () => {
    const target = $("friendAddInput").value.trim();
    if (!target) return;
    $("friendsStatus").textContent = "Enviando solicitud...";
    try {
      const res = await api("/api/hub/social/friends/request", {
        method: "POST",
        body: JSON.stringify({ target }),
      });
      $("friendAddInput").value = "";
      $("friendsStatus").textContent =
        res.state === "accepted"
          ? "¡Ahora son amigos!"
          : res.state === "already_friends"
          ? "Ya está en tu lista de amigos."
          : "Solicitud enviada.";
      await loadSocial();
    } catch (err) {
      $("friendsStatus").textContent = err.message;
    }
  });

  $("btnInviteAccept").addEventListener("click", async () => {
    if (!pendingInvite) return;
    const inv = pendingInvite;
    $("inviteToast").classList.add("hidden");
    try {
      if (inv.gameId === "gears3" || inv.gameId === "gow3") {
        await api("/api/hub/social/invite/accept", {
          method: "POST",
          body: JSON.stringify({ inviteId: inv.id, gameId: inv.gameId, roomCode: inv.roomCode || "" }),
        });
      } else {
        await api("/api/hub/social/invite/ack", {
          method: "POST",
          body: JSON.stringify({ inviteId: inv.id }),
        }).catch(() => {});
        if (inv.gameId === "pgr2" && inv.joinIp) {
          await api("/api/hub/online/join", {
            method: "POST",
            body: JSON.stringify({ joinIp: inv.joinIp, launch: true }),
          });
        } else {
          await api("/api/hub/launch", {
            method: "POST",
            body: JSON.stringify({ gameId: inv.gameId }),
          });
        }
      }
    } catch (err) {
      if ($("friendsStatus")) $("friendsStatus").textContent = err.message;
    }
    loadSocial();
  });

  $("btnInviteDismiss").addEventListener("click", async () => {
    if (!pendingInvite) return;
    const inv = pendingInvite;
    await api("/api/hub/social/invite/ack", {
      method: "POST",
      body: JSON.stringify({ inviteId: inv.id }),
    }).catch(() => {});
    $("inviteToast").classList.add("hidden");
    loadSocial();
  });

  // Shift+Tab toggles Steam-style Friends overlay anywhere in Game Hub.
  window.addEventListener("keydown", (e) => {
    if (e.shiftKey && e.key === "Tab") {
      e.preventDefault();
      toggleFriendsOverlay();
    } else if (e.key === "Escape") {
      if (!$("profileModal").classList.contains("hidden")) closeProfileModal();
      else if (!$("friendsOverlay").classList.contains("hidden")) $("friendsOverlay").classList.add("hidden");
    }
  });

  // Initial load & presence heartbeat every 20s.
  loadProfile(false).then(() => loadSocial());
  pollTimer = setInterval(() => {
    if (profileState.loggedIn) loadSocial();
  }, 20000);
})();
