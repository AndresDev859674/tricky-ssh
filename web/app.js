const terminalContainer = document.getElementById('terminal-container');
const tabsList = document.getElementById('tabs-list');
const TERMINAL_FONT = getComputedStyle(document.documentElement)
    .getPropertyValue('--tricky-font').trim() || "'JetBrains Mono', monospace";
let tabs = [];
let activeTabIndex = -1;

const cpuHistory = new Array(30).fill(0);
const ramHistory = new Array(30).fill(0);
let cpuPeakVal = 0;
let ramPeakVal = 0;
let lastStatsData = null;

function showNotification(msg) {
    const container = document.getElementById('toast-container');
    if (!container) return;

    const toast = document.createElement('div');
    toast.className = 'toast-msg';
    toast.innerHTML = `<span>${msg}</span><span class="toast-close" onclick="this.parentElement.remove()">[x]</span>`;

    container.appendChild(toast);

    setTimeout(() => {
        if (toast.parentElement) toast.remove();
    }, 4000);
}

function toB64(str) { return btoa(unescape(encodeURIComponent(str))); }
function fromB64(str) { return decodeURIComponent(escape(atob(str))); }

function closeModal(id) { document.getElementById(id).style.display = 'none'; }

function cssVar(name, fallback) {
    const value = getComputedStyle(document.body).getPropertyValue(name).trim();
    return value || fallback;
}

function hexToRgba(hex, alpha) {
    const raw = String(hex || '').replace('#', '');
    const full = raw.length === 3 ? raw.split('').map(c => c + c).join('') : raw;
    const num = parseInt(full, 16);
    if (full.length !== 6 || Number.isNaN(num)) return `rgba(255, 255, 255, ${alpha})`;
    return `rgba(${(num >> 16) & 255}, ${(num >> 8) & 255}, ${num & 255}, ${alpha})`;
}

function drawSparkline(canvasId, dataArray, maxVal, color) {
    const cvs = document.getElementById(canvasId);
    if (!cvs) return;
    const ctx = cvs.getContext('2d');
    const w = cvs.width;
    const h = cvs.height;

    ctx.clearRect(0, 0, w, h);

    ctx.strokeStyle = cssVar('--panel-border', '#1a1a1a');
    ctx.lineWidth = 1;
    for (let y = 0; y < h; y += 25) {
        ctx.beginPath(); ctx.moveTo(0, y); ctx.lineTo(w, y); ctx.stroke();
    }

    if (!dataArray || dataArray.length < 2) return;

    const step = w / (dataArray.length - 1);
    const points = dataArray.map((val, i) => {
        const norm = Math.min(1.0, Math.max(0.0, val / (maxVal || 1)));
        return { x: i * step, y: h - (norm * (h - 12)) - 6 };
    });

    ctx.beginPath();
    ctx.moveTo(0, h);
    points.forEach(p => ctx.lineTo(p.x, p.y));
    ctx.lineTo(w, h);
    ctx.closePath();

    const grad = ctx.createLinearGradient(0, 0, 0, h);
    grad.addColorStop(0, hexToRgba(color, 0.25));
    grad.addColorStop(1, hexToRgba(color, 0.0));
    ctx.fillStyle = grad;
    ctx.fill();

    ctx.beginPath();
    ctx.strokeStyle = color;
    ctx.lineWidth = 2;
    points.forEach((p, i) => {
        if (i === 0) ctx.moveTo(p.x, p.y);
        else ctx.lineTo(p.x, p.y);
    });
    ctx.stroke();
}

function openCpuModal() {
    document.getElementById('cpu-modal').style.display = 'block';
    updateCpuModalUI();
}

function updateCpuModalUI() {
    if (!lastStatsData) return;
    drawSparkline('cpu-graph', cpuHistory, 100, cssVar('--accent', '#ffffff'));
    document.getElementById('cpu-m-usage').innerText = lastStatsData.cpu + '%';
    document.getElementById('cpu-m-peak').innerText = cpuPeakVal + '%';
    document.getElementById('cpu-m-sockets').innerText = lastStatsData.cpu_sockets || 1;
    document.getElementById('cpu-m-cores').innerText = lastStatsData.cpu_count;
    document.getElementById('cpu-m-load').innerText = lastStatsData.load_avg.join(', ');
}

function openRamModal() {
    document.getElementById('ram-modal').style.display = 'block';
    updateRamModalUI();
}

function updateRamModalUI() {
    if (!lastStatsData) return;
    drawSparkline('ram-graph', ramHistory, lastStatsData.mem_total, cssVar('--accent', '#ffffff'));
    document.getElementById('ram-m-used').innerText = lastStatsData.mem_used + ' / ' + lastStatsData.mem_total + ' MB';
    document.getElementById('ram-m-peak').innerText = ramPeakVal + ' MB';
    document.getElementById('ram-m-avail').innerText = lastStatsData.mem_avail + ' MB';
    document.getElementById('ram-m-free').innerText = lastStatsData.mem_free + ' MB';
}

async function openDiskModal() {
    document.getElementById('disk-modal').style.display = 'block';
    try {
        const res = await fetch('/api/disk_details');
        if (res.ok) {
            const mounts = await res.json();
            const tbody = document.getElementById('disk-m-body');
            tbody.innerHTML = '';
            mounts.forEach(m => {
                const tr = document.createElement('tr');
                tr.innerHTML = `<td>${m.mount}</td><td>${m.total}</td><td>${m.used}</td><td>${m.free}</td><td>${m.pct}</td>`;
                tbody.appendChild(tr);
            });
        }
    } catch (e) {}
}

function stopStream(tabObj) {
    if (tabObj.eventSource) {
        try { tabObj.eventSource.close(); } catch (e) {}
        tabObj.eventSource = null;
    }
    if (tabObj.pollTimer) {
        clearTimeout(tabObj.pollTimer);
        tabObj.pollTimer = null;
    }
    tabObj.streamMode = null;
}

async function pollOutput(tabObj) {
    if (tabObj.streamMode !== 'poll') return;
    try {
        const res = await fetch('/api/read?sid=' + tabObj.sid + '&t=' + Date.now(), { cache: 'no-store' });
        if (res.ok) {
            const payload = await res.json();
            if (payload.output) tabObj.term.write(payload.output);
            if (payload.exited) tabObj.term.write('\r\n[process exited]\r\n');
        }
    } catch (e) {}
    if (tabObj.streamMode === 'poll') {
        tabObj.pollTimer = setTimeout(() => pollOutput(tabObj), 120);
    }
}

function connectStream(tabObj) {
    stopStream(tabObj);

    // Prefer SSE; fall back to polling if SSE doesn't deliver data quickly
    // (common with tunnels/proxies that buffer event streams).
    let gotData = false;
    const es = new EventSource('/api/stream?sid=' + tabObj.sid);
    tabObj.eventSource = es;
    tabObj.streamMode = 'sse';

    const fallbackTimer = setTimeout(() => {
        if (!gotData && tabObj.eventSource === es) {
            try { es.close(); } catch (e) {}
            tabObj.eventSource = null;
            tabObj.streamMode = 'poll';
            pollOutput(tabObj);
        }
    }, 2500);

    es.onmessage = (e) => {
        gotData = true;
        try {
            const payload = JSON.parse(e.data);
            if (payload.output) tabObj.term.write(payload.output);
            if (payload.reset) tabObj.term.reset();
        } catch (err) {}
    };
    es.onerror = () => {
        if (!gotData && tabObj.eventSource === es) {
            clearTimeout(fallbackTimer);
            try { es.close(); } catch (e) {}
            tabObj.eventSource = null;
            tabObj.streamMode = 'poll';
            pollOutput(tabObj);
        }
        // If data already flowed, let EventSource auto-reconnect.
    };
}

function createNewTab() {
    const sid = Math.random().toString(36).substring(2) + Date.now().toString(36);
    const tabId = 'tab_' + sid;

    const termEl = document.createElement('div');
    termEl.id = 'term_' + sid;
    termEl.className = 'term-instance';
    terminalContainer.appendChild(termEl);

    const term = new Terminal({
        cursorBlink: true,
        cursorStyle: 'block',
        fontFamily: TERMINAL_FONT,
        fontSize: 15,
        fontWeight: '500',
        fontWeightBold: '700',
        lineHeight: 1.15,
        letterSpacing: 0,
        scrollback: 10000,
        convertEol: false,
        theme: {
            background: '#000000',
            foreground: '#aaaaaa',
            cursor: '#aaaaaa',
            cursorAccent: '#000000',
            selectionBackground: '#ffffff33',
            black: '#000000', red: '#aa0000', green: '#00aa00', yellow: '#aa5500', blue: '#0000aa', magenta: '#aa00aa', cyan: '#00aaaa', white: '#aaaaaa',
            brightBlack: '#555555', brightRed: '#ff5555', brightGreen: '#55ff55', brightYellow: '#ffff55', brightBlue: '#5555ff', brightMagenta: '#ff55ff', brightCyan: '#55ffff', brightWhite: '#ffffff'
        }
    });

    const fitAddon = new FitAddon.FitAddon();
    term.loadAddon(fitAddon);

    if (window.ImageAddon) {
        term.loadAddon(new ImageAddon.ImageAddon({ sixelSupport: true }));
    }

    term.open(termEl);

    term.onData(data => {
        fetch('/api/input?sid=' + sid, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ input: data }),
            keepalive: true
        }).catch(() => {});
    });

    const tabObj = {
        id: tabId,
        sid: sid,
        term: term,
        fitAddon: fitAddon,
        element: termEl,
        eventSource: null
    };

    connectStream(tabObj);

    tabs.push(tabObj);
    renderTabs();
    switchTab(tabs.length - 1);
}

function renderTabs() {
    tabsList.innerHTML = '';
    tabs.forEach((tab, index) => {
        const tabEl = document.createElement('div');
        tabEl.className = 'tab-item' + (index === activeTabIndex ? ' active' : '');
        const icon = '<i class="fa-solid fa-terminal" aria-hidden="true" style="margin-right:6px;"></i>';
        tabEl.innerHTML = `<span>${icon}Terminal ${index + 1}</span>` +
            (tabs.length > 1 ? `<span class="close-btn" onclick="event.stopPropagation(); closeTab(${index})">&times;</span>` : '');
        tabEl.onclick = () => switchTab(index);
        tabsList.appendChild(tabEl);
    });
}

function switchTab(index) {
    if (index < 0 || index >= tabs.length) return;
    activeTabIndex = index;

    tabs.forEach((tab, i) => {
        if (i === activeTabIndex) {
            tab.element.classList.add('active');
        } else {
            tab.element.classList.remove('active');
        }
    });

    renderTabs();

    // Allow DOM reflow before fitting xterm dimensions
    requestAnimationFrame(() => {
        setTimeout(() => {
            sendResize();
            if (tabs[activeTabIndex]) tabs[activeTabIndex].term.focus();
        }, 30);
    });
}

function closeTab(index) {
    if (tabs.length <= 1) return;
    const tab = tabs[index];
    stopStream(tab);
    tab.element.remove();
    tabs.splice(index, 1);

    if (activeTabIndex >= tabs.length) {
        activeTabIndex = tabs.length - 1;
    }
    switchTab(activeTabIndex);
}

function sendResize() {
    if (activeTabIndex < 0 || !tabs[activeTabIndex]) return;
    const activeTab = tabs[activeTabIndex];
    if (!activeTab.element.classList.contains('active')) return;

    try {
        activeTab.fitAddon.fit();
        fetch('/api/resize?sid=' + activeTab.sid, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ cols: activeTab.term.cols, rows: activeTab.term.rows })
        }).catch(() => {});
    } catch (err) {}
}

let resizeScheduled = false;
function scheduleResize() {
    if (resizeScheduled) return;
    resizeScheduled = true;
    requestAnimationFrame(() => {
        resizeScheduled = false;
        sendResize();
    });
}

function changeFontSize(delta) {
    if (activeTabIndex >= 0 && tabs[activeTabIndex]) {
        const term = tabs[activeTabIndex].term;
        const currentSize = term.options.fontSize || 15;
        const newSize = Math.max(10, Math.min(30, currentSize + delta));
        term.options.fontSize = newSize;
        sendResize();
    }
}

// Load the icon font ahead of time so xterm can measure powerline glyphs
// (e.g. U+E0B0) correctly on the first paint.
if (document.fonts && document.fonts.load) {
    document.fonts.load('15px "Tricky Nerd Mono"', '\ue0b0').catch(() => {});
}
document.fonts.ready.then(() => scheduleResize());
window.addEventListener('resize', scheduleResize);
if ('ResizeObserver' in window) {
    new ResizeObserver(scheduleResize).observe(terminalContainer);
}

const tabBar = document.getElementById('tab-bar');
let tabBarOpen = false;

function toggleTabBar() {
    tabBarOpen = !tabBarOpen;
    tabBar.style.display = tabBarOpen ? 'flex' : 'none';
    scheduleResize();
}

const bottomBar = document.getElementById('bottom-bar');
const morePanel = document.getElementById('more-panel');
const moreBtn = document.getElementById('more-btn');
let menuOpen = false;

function toggleMenu() {
    menuOpen = !menuOpen;
    if (menuOpen) {
        bottomBar.style.display = 'flex';
        updateStats();
    } else {
        bottomBar.style.display = 'none';
        closeMoreMenu();
    }
    if (tabs[activeTabIndex]) tabs[activeTabIndex].term.focus();
    scheduleResize();
}

function closeMoreMenu() {
    if (!morePanel) return;
    morePanel.classList.remove('open');
    if (moreBtn) moreBtn.setAttribute('aria-expanded', 'false');
}

function toggleMoreMenu() {
    if (!morePanel) return;
    const open = morePanel.classList.toggle('open');
    if (moreBtn) moreBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
}

document.addEventListener('click', (e) => {
    if (!e.target.closest('#more-menu')) closeMoreMenu();
});

document.querySelectorAll('#more-panel button').forEach(btn => {
    btn.addEventListener('click', closeMoreMenu);
});

window.addEventListener('keydown', (e) => {
    if (e.key === 'F1' && !e.shiftKey) {
        e.preventDefault(); e.stopPropagation();
        toggleMenu();
    } else if (e.key === 'F2' || (e.key === 'F1' && e.shiftKey)) {
        e.preventDefault(); e.stopPropagation();
        toggleTabBar();
    } else if (e.ctrlKey && (e.key === '+' || e.key === '=' || e.key === 'Add')) {
        e.preventDefault(); e.stopPropagation();
        changeFontSize(1);
    } else if (e.ctrlKey && (e.key === '-' || e.key === 'Subtract')) {
        e.preventDefault(); e.stopPropagation();
        changeFontSize(-1);
    }
}, true);

function takeSnapshot() {
    const activeTab = tabs[activeTabIndex];
    if (!activeTab) return;

    const canvases = activeTab.element.querySelectorAll('canvas');
    if (canvases.length === 0) return;

    let maxW = 0, maxH = 0;
    canvases.forEach(c => {
        if (c.width > maxW) maxW = c.width;
        if (c.height > maxH) maxH = c.height;
    });

    if (maxW === 0 || maxH === 0) return;

    const merged = document.createElement('canvas');
    merged.width = maxW;
    merged.height = maxH;
    const ctx = merged.getContext('2d');

    ctx.fillStyle = '#000000';
    ctx.fillRect(0, 0, merged.width, merged.height);

    canvases.forEach(c => {
        if (c.width > 0 && c.height > 0) {
            try {
                ctx.drawImage(c, 0, 0);
            } catch (err) {}
        }
    });

    try {
        const a = document.createElement('a');
        a.download = `tricky-snapshot-${Date.now()}.png`;
        a.href = merged.toDataURL('image/png');
        a.click();
        showNotification('[SYS] Snapshot saved');
    } catch (err) {
        showNotification('[ERR] Snapshot failed');
    }
}

// Process Monitor
let procsInterval = null;

function showProcessesModal() {
    document.getElementById('procs-modal').style.display = 'block';
    refreshProcesses();
    if (!procsInterval) procsInterval = setInterval(refreshProcesses, 1500);
}

function closeProcessesModal() {
    document.getElementById('procs-modal').style.display = 'none';
    if (procsInterval) { clearInterval(procsInterval); procsInterval = null; }
}

async function refreshProcesses() {
    try {
        const res = await fetch('/api/procs');
        if (res.ok) {
            const procs = await res.json();
            const tbody = document.getElementById('procs-body');
            tbody.innerHTML = '';
            procs.forEach(p => {
                const tr = document.createElement('tr');
                tr.innerHTML = `<td>${p.pid}</td><td>${p.user}</td><td>${p.cpu}</td><td>${p.mem}</td><td>${p.cmd}</td>
                    <td><button class="action-btn" onclick="killProcess(${p.pid})">[kill]</button></td>`;
                tbody.appendChild(tr);
            });
        }
    } catch (e) {}
}

async function killProcess(pid) {
    await fetch('/api/kill', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ pid: pid })
    });
    setTimeout(refreshProcesses, 300);
}

// File Explorer Modal Logic
let currentExplorerPath = '';

function showFilesModal() {
    document.getElementById('files-modal').style.display = 'block';
    refreshFiles(currentExplorerPath);
}

function closeFilesModal() {
    document.getElementById('files-modal').style.display = 'none';
}

const THEME_KEY = 'tricky-ssh-theme';
const THEMES = ['dark', 'gruvbox', 'rose-pine', 'tokyo-night', 'catppuccin-mocha'];

function normalizeTheme(theme) {
    if (THEMES.includes(theme)) return theme;
    return 'dark';
}

function applyTheme(theme) {
    const t = normalizeTheme(theme);
    THEMES.forEach(name => document.body.classList.toggle('theme-' + name, name === t));
    try { localStorage.setItem(THEME_KEY, t); } catch (e) {}
    document.querySelectorAll('input[name="theme"]').forEach(input => {
        input.checked = input.value === t;
    });
    renderTabs();
}

let themeListenersBound = false;

function initTheme() {
    let theme = 'dark';
    try { theme = localStorage.getItem(THEME_KEY) || 'dark'; } catch (e) {}
    applyTheme(theme);
    if (themeListenersBound) return;
    themeListenersBound = true;
    document.querySelectorAll('input[name="theme"]').forEach(input => {
        input.addEventListener('change', () => applyTheme(input.value));
    });
}

function openConfigModal() {
    initTheme();
    document.getElementById('config-modal').style.display = 'block';
}

async function openSystemModal() {
    const modal = document.getElementById('system-modal');
    modal.style.display = 'block';

    const fields = {
        'system-hostname': 'hostname',
        'system-os': 'os',
        'system-kernel': 'kernel',
        'system-arch': 'architecture',
        'system-cpu': 'cpu',
        'system-memory': 'memory_total',
        'system-uptime': 'uptime'
    };
    Object.keys(fields).forEach(id => {
        const el = document.getElementById(id);
        el.textContent = 'Loading...';
        el.style.whiteSpace = 'normal';
        el.style.wordBreak = 'break-word';
    });
    document.getElementById('system-cores').textContent = '...';
    document.getElementById('system-gpu').textContent = 'Loading...';
    document.getElementById('system-gpu').style.whiteSpace = 'normal';
    document.getElementById('system-gpu').style.wordBreak = 'break-word';

    const tbody = document.getElementById('system-drivers-body');
    tbody.innerHTML = '';
    try {
        const res = await fetch('/api/system', { cache: 'no-store' });
        if (!res.ok) throw new Error('HTTP ' + res.status);
        const info = await res.json();
        Object.keys(fields).forEach(id => {
            document.getElementById(id).textContent = info[fields[id]] || 'N/A';
        });
        document.getElementById('system-cores').textContent =
            (info.cpu_cores || 'N/A') + ' / ' + (info.cpu_threads || 'N/A');
        document.getElementById('system-gpu').textContent =
            Array.isArray(info.gpus) && info.gpus.length ? info.gpus.join('\n') : 'Not detected';

        const groups = Array.isArray(info.drivers) ? info.drivers : [];
        if (!groups.length) {
            const row = tbody.insertRow();
            row.insertCell().textContent = 'DRIVERS';
            row.insertCell().textContent = 'N/A';
        }
        groups.forEach(group => {
            const row = tbody.insertRow();
            row.insertCell().textContent = group.name || 'DRIVERS';
            row.insertCell().textContent = (group.modules || []).join(', ') || 'N/A';
        });
    } catch (e) {
        Object.keys(fields).forEach(id => {
            document.getElementById(id).textContent = 'N/A';
        });
        document.getElementById('system-cores').textContent = 'N/A';
        document.getElementById('system-gpu').textContent = 'N/A';
        const row = tbody.insertRow();
        row.insertCell().textContent = 'ERROR';
        row.insertCell().textContent = String(e);
    }
}

function navigateToInputPath() {
    const inputVal = document.getElementById('files-path-input').value;
    refreshFiles(inputVal);
}

function openB64Path(b64) { refreshFiles(fromB64(b64)); }
function downloadB64File(b64) {
    const path = fromB64(b64);
    window.location.href = '/api/files/download?path=' + encodeURIComponent(path);
}

function downloadCurrentDir() {
    if (currentExplorerPath) {
        window.location.href = '/api/files/download_dir?path=' + encodeURIComponent(currentExplorerPath);
    }
}

function triggerUploadToCurrentDir() {
    document.getElementById('explorer-file-input').click();
}

async function uploadSelectedFile(e) {
    const file = e.target.files[0];
    if (!file) return;

    showNotification('[SYS] Uploading ' + file.name + '...');

    try {
        const res = await fetch('/api/upload?target_dir=' + encodeURIComponent(currentExplorerPath), {
            method: 'POST',
            headers: {
                'Content-Type': 'application/octet-stream',
                'X-File-Name': encodeURIComponent(file.name)
            },
            body: file
        });
        if (res.ok) {
            showNotification('[SYS] Uploaded: ' + file.name);
            refreshFiles(currentExplorerPath);
        } else {
            showNotification('[ERR] Upload failed: ' + file.name);
        }
    } catch (err) {
        showNotification('[ERR] Upload error: ' + file.name);
    }
    e.target.value = '';
}

async function deleteB64Item(b64) {
    const path = fromB64(b64);
    await fetch('/api/files/delete', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ path: path })
    });
    setTimeout(() => refreshFiles(currentExplorerPath), 300);
}

async function refreshFiles(path = '') {
    try {
        const res = await fetch('/api/files?path=' + encodeURIComponent(path));
        if (res.ok) {
            const data = await res.json();
            currentExplorerPath = data.current_path;
            document.getElementById('files-path-input').value = currentExplorerPath;

            const tbody = document.getElementById('files-body');
            tbody.innerHTML = '';

            if (data.parent_path) {
                const parentTr = document.createElement('tr');
                parentTr.innerHTML = `<td>..</td><td>DIR</td><td>-</td>
                    <td><button class="action-btn" onclick="openB64Path('${toB64(data.parent_path)}')">[open]</button></td>`;
                tbody.appendChild(parentTr);
            }

            data.files.forEach(f => {
                const tr = document.createElement('tr');
                const b64Path = toB64(f.path);
                if (f.is_dir) {
                    tr.innerHTML = `<td>${f.name}</td><td>DIR</td><td>-</td>
                        <td><button class="action-btn" onclick="openB64Path('${b64Path}')">[open]</button>
                        <button class="action-btn" onclick="deleteB64Item('${b64Path}')">[del]</button></td>`;
                } else {
                    tr.innerHTML = `<td>${f.name}</td><td>FILE</td><td>${f.size}</td>
                        <td><button class="action-btn" onclick="downloadB64File('${b64Path}')">[dl]</button>
                        <button class="action-btn" onclick="deleteB64Item('${b64Path}')">[del]</button></td>`;
                }
                tbody.appendChild(tr);
            });
        }
    } catch (e) {}
}

function updateStatsWarning(data, ramPct, diskPct) {
    const icon = document.getElementById('stats-warning');
    if (!icon) return;

    const reasons = [];
    if (data.cpu > 70) {
        reasons.push(`CPU: ${data.cpu}% (limit 70%)`);
    }
    if (ramPct > 80) {
        reasons.push(`RAM: ${data.mem_used}/${data.mem_total} MB (${ramPct.toFixed(0)}%, limit 80%)`);
    }
    if (diskPct > 85) {
        reasons.push(`DISK: ${data.disk_used}/${data.disk_total} GB (${diskPct.toFixed(0)}%, limit 85%)`);
    }

    if (reasons.length === 0) {
        icon.hidden = true;
        icon.removeAttribute('data-tooltip');
        icon.setAttribute('aria-label', 'No resource warnings');
        return;
    }

    const message = 'High resource usage:\n' + reasons.join('\n');
    icon.hidden = false;
    icon.dataset.tooltip = message;
    icon.setAttribute('aria-label', message);
}

async function updateStats() {
    if (!menuOpen || activeTabIndex < 0) return;
    try {
        const res = await fetch('/api/stats?sid=' + tabs[activeTabIndex].sid);
        if (res.ok) {
            const data = await res.json();
            lastStatsData = data;

            cpuHistory.shift(); cpuHistory.push(data.cpu);
            ramHistory.shift(); ramHistory.push(data.mem_used);

            cpuPeakVal = Math.max(cpuPeakVal, data.cpu);
            ramPeakVal = Math.max(ramPeakVal, data.mem_used);

            document.getElementById('cpu-val').innerText = data.cpu + '%';
            document.getElementById('cpu-led').className = 'led ' + (data.cpu > 70 ? 'alert' : '');

            document.getElementById('ram-val').innerText = data.mem_used + '/' + data.mem_total + ' MB';
            const ramPct = (data.mem_used / (data.mem_total || 1)) * 100;
            document.getElementById('ram-led').className = 'led ' + (ramPct > 80 ? 'alert' : '');

            document.getElementById('disk-val').innerText = data.disk_used + '/' + data.disk_total + ' GB';
            const diskPct = (data.disk_used / (data.disk_total || 1)) * 100;
            document.getElementById('disk-led').className = 'led ' + (diskPct > 85 ? 'alert' : '');
            updateStatsWarning(data, ramPct, diskPct);

            if (document.getElementById('cpu-modal').style.display === 'block') updateCpuModalUI();
            if (document.getElementById('ram-modal').style.display === 'block') updateRamModalUI();
        }
    } catch (e) {}
}

setInterval(updateStats, 2000);

const dragOverlay = document.getElementById('drag-overlay');
window.addEventListener('dragover', (e) => { e.preventDefault(); dragOverlay.style.display = 'flex'; });
window.addEventListener('dragleave', (e) => { if (e.clientX <= 0 || e.clientY <= 0) dragOverlay.style.display = 'none'; });
window.addEventListener('drop', async (e) => {
    e.preventDefault();
    dragOverlay.style.display = 'none';

    if (e.dataTransfer.files.length > 0 && activeTabIndex >= 0) {
        const file = e.dataTransfer.files[0];
        const activeTab = tabs[activeTabIndex];
        activeTab.term.write(`\r\n\x1b[1;33m[SYS] Uploading ${file.name} (${file.size} bytes)...\x1b[0m\r\n`);
        showNotification('[SYS] Uploading ' + file.name + '...');

        try {
            const res = await fetch('/api/upload?sid=' + activeTab.sid, {
                method: 'POST',
                headers: {
                    'Content-Type': 'application/octet-stream',
                    'X-File-Name': encodeURIComponent(file.name)
                },
                body: file
            });

            if (res.ok) {
                activeTab.term.write(`\x1b[1;32m[SYS] Upload complete: ./${file.name}\x1b[0m\r\n`);
                showNotification('[SYS] Uploaded: ' + file.name);
                fetch('/api/input?sid=' + activeTab.sid, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ input: "\r" })
                }).catch(() => {});
            } else {
                activeTab.term.write(`\x1b[1;31m[ERR] Upload failed.\x1b[0m\r\n`);
                showNotification('[ERR] Upload failed: ' + file.name);
            }
        } catch (err) {
            activeTab.term.write(`\x1b[1;31m[ERR] Upload error.\x1b[0m\r\n`);
            showNotification('[ERR] Upload error: ' + file.name);
        }
    }
});

function downloadWorkspace() {
    if (activeTabIndex >= 0) {
        window.location.href = '/api/download?sid=' + tabs[activeTabIndex].sid;
    }
}

function clearScreen() {
    if (activeTabIndex >= 0) {
        const activeTab = tabs[activeTabIndex];
        activeTab.term.clear();
        fetch('/api/input?sid=' + activeTab.sid, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ input: "\x0c" })
        }).catch(() => {});
    }
}

async function restartShell() {
    if (activeTabIndex < 0) return;
    const activeTab = tabs[activeTabIndex];
    showNotification('[SYS] Restarting shell session...');

    try {
        const res = await fetch('/api/restart?sid=' + activeTab.sid, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ cols: activeTab.term.cols, rows: activeTab.term.rows })
        });
        if (!res.ok) throw new Error('restart failed');

        activeTab.term.reset();
        activeTab.term.clear();
        connectStream(activeTab);
        setTimeout(() => { sendResize(); activeTab.term.focus(); }, 60);
        showNotification('[SYS] Shell restarted successfully');
    } catch (err) {
        showNotification('[ERR] Failed to restart shell');
    }
}

let audioEl = null;
let audioEnabled = true;

function initAudio() {
    if (!audioEnabled) return;
    if (audioEl) {
        audioEl.pause();
        audioEl.src = '';
        audioEl = null;
    }

    // The server refuses capture when the SSH target is a different machine.
    // Reflect that instead of retrying a stream that can never produce audio.
    fetch('/api/audio/status', { cache: 'no-store' }).then(async (res) => {
        if (res.ok) {
            const status = await res.json();
            if (status && status.disabled) {
                audioEnabled = false;
                const btn = document.getElementById('audio-btn');
                if (btn) btn.innerText = '[Audio: OFF]';
                return;
            }
        }
        startAudioStream();
    }).catch(() => startAudioStream());
}

function startAudioStream() {
    if (!audioEnabled || activeTabIndex < 0) return;
    audioEl = new Audio('/api/audio?sid=' + tabs[activeTabIndex].sid + '&t=' + Date.now());

    audioEl.onerror = handleAudioDrop;
    audioEl.onended = handleAudioDrop;
    audioEl.onstalled = handleAudioDrop;

    audioEl.play().then(() => {
        const btn = document.getElementById('audio-btn');
        if (btn) btn.innerText = '[Audio: ON]';
    }).catch(() => {});
}

let reconnectTimer = null;
function handleAudioDrop() {
    if (!audioEnabled) return;
    if (reconnectTimer) clearTimeout(reconnectTimer);
    reconnectTimer = setTimeout(() => {
        initAudio();
    }, 1500);
}

function toggleAudio() {
    const btn = document.getElementById('audio-btn');
    if (!audioEnabled) {
        audioEnabled = true;
        btn.innerText = '[Audio: ON]';
        initAudio();
    } else {
        audioEnabled = false;
        btn.innerText = '[Audio: OFF]';
        if (audioEl) {
            audioEl.pause();
            audioEl.src = '';
            audioEl = null;
        }
    }
}

const WELCOME_DISMISS_KEY = 'tricky-ssh-welcome-dismissed';

function closeWelcome(remember) {
    const overlay = document.getElementById('welcome-overlay');
    if (!overlay) return;
    if (remember) {
        try { localStorage.setItem(WELCOME_DISMISS_KEY, '1'); } catch (e) {}
    }
    overlay.hidden = true;
}

async function initWelcome() {
    const overlay = document.getElementById('welcome-overlay');
    const content = document.getElementById('welcome-content');
    const closeBtn = document.getElementById('welcome-close');
    const dontShowBtn = document.getElementById('welcome-dont-show');
    if (!overlay || !content) return;

    closeBtn?.addEventListener('click', () => closeWelcome(false));
    dontShowBtn?.addEventListener('click', () => closeWelcome(true));
    overlay.addEventListener('click', (e) => {
        if (e.target === overlay) closeWelcome(false);
    });

    let dismissed = false;
    try { dismissed = localStorage.getItem(WELCOME_DISMISS_KEY) === '1'; } catch (e) {}
    if (dismissed) return;

    try {
        const res = await fetch('/api/welcome', { cache: 'no-store' });
        if (!res.ok) return;
        const data = await res.json();
        if (!data.enabled) return;
        content.innerHTML = data.html || '';
        overlay.hidden = false;
    } catch (e) {}
}

// Owner approval gate -------------------------------------------------------

const APPROVAL_POLL_MS = 2000;
let approvalTimer = null;
let approvalChecking = false;
let uiStarted = false;

function startUI() {
    if (uiStarted) return;
    uiStarted = true;
    const overlay = document.getElementById('approval-overlay');
    if (overlay) overlay.hidden = true;
    createNewTab();
    initAudio();
    initWelcome();
}

function renderApproval(data) {
    const overlay = document.getElementById('approval-overlay');
    if (!overlay) {
        startUI();
        return;
    }
    const denied = data.status === 'denied';
    document.getElementById('approval-title').textContent = denied ? 'Access denied' : 'Waiting for the owner';
    document.getElementById('approval-message').textContent = denied
        ? 'The owner denied this browser access to the terminal.'
        : 'This browser is asking for permission to open a terminal.';
    document.getElementById('approval-id').textContent = data.request_id || '\u2014';
    document.getElementById('approval-address').textContent = data.address || 'unknown';
    document.getElementById('approval-hint').textContent = denied
        ? 'Ask the owner to approve this request from the owner console.'
        : 'Ask the server owner to approve this request from the owner console.';
    overlay.hidden = false;
}

async function checkApproval() {
    try {
        const res = await fetch('/api/approval', { cache: 'no-store' });
        if (!res.ok) throw new Error('HTTP ' + res.status);
        return await res.json();
    } catch (err) {
        return { enabled: true, status: 'pending', request_id: '', address: 'server unreachable' };
    }
}

async function pollApproval() {
    if (approvalChecking) return;
    approvalChecking = true;
    const data = await checkApproval();
    approvalChecking = false;
    if (!data.enabled || data.status === 'approved') {
        if (approvalTimer) clearTimeout(approvalTimer);
        approvalTimer = null;
        startUI();
        return;
    }
    renderApproval(data);
    approvalTimer = setTimeout(pollApproval, APPROVAL_POLL_MS);
}

async function initApproval() {
    const data = await checkApproval();
    if (!data.enabled || data.status === 'approved') {
        startUI();
        return;
    }
    renderApproval(data);
    approvalTimer = setTimeout(pollApproval, APPROVAL_POLL_MS);
}

document.getElementById('approval-retry')?.addEventListener('click', () => {
    if (approvalTimer) clearTimeout(approvalTimer);
    approvalTimer = null;
    pollApproval();
});

window.addEventListener('load', initApproval);
initTheme();
