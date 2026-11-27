HTML_PAGE = r"""<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <title>tricky-ssh console</title>
    <link rel="preconnect" href="https://fonts.googleapis.com">
    <link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
    <link href="https://fonts.googleapis.com/css2?family=JetBrains+Mono:wght@500;700&display=swap" rel="stylesheet">
    <link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/xterm@5.3.0/css/xterm.css" />
    <script src="https://cdn.jsdelivr.net/npm/xterm@5.3.0/lib/xterm.js"></script>
    <script src="https://cdn.jsdelivr.net/npm/xterm-addon-fit@0.8.0/lib/xterm-addon-fit.js"></script>
    <script src="https://cdn.jsdelivr.net/npm/xterm-addon-image@0.6.0/lib/xterm-addon-image.js"></script>
    <style>
        /* Powerline/Nerd Font glyphs (e.g. U+E0B0) live in the private use area and
           are missing from plain JetBrains Mono. Use an installed Nerd Font when
           available, otherwise fetch the Mono variant from the CDN. */
        @font-face {
            font-family: 'Tricky Nerd Mono';
            src: local('JetBrainsMono Nerd Font Mono'), local('JetBrains Mono Nerd Font Mono'),
                 local('JetBrainsMono Nerd Font'), local('JetBrains Mono Nerd Font'),
                 url('https://cdn.jsdelivr.net/gh/ryanoasis/nerd-fonts@v3.4.0/patched-fonts/JetBrainsMono/Ligatures/Regular/JetBrainsMonoNerdFontMono-Regular.ttf') format('truetype');
            font-weight: 400;
            font-style: normal;
            font-display: swap;
        }
        @font-face {
            font-family: 'Tricky Nerd Mono';
            src: local('JetBrainsMono Nerd Font Mono Bold'), local('JetBrainsMono Nerd Font Mono'),
                 local('JetBrainsMono Nerd Font Bold'), local('JetBrainsMono Nerd Font'),
                 url('https://cdn.jsdelivr.net/gh/ryanoasis/nerd-fonts@v3.4.0/patched-fonts/JetBrainsMono/Ligatures/Bold/JetBrainsMonoNerdFontMono-Bold.ttf') format('truetype');
            font-weight: 700;
            font-style: normal;
            font-display: swap;
        }
        :root {
            --tricky-font: 'JetBrainsMono Nerd Font Mono', 'JetBrains Mono Nerd Font Mono', 'JetBrains Mono', 'Tricky Nerd Mono', 'DejaVu Sans Mono', 'Liberation Mono', monospace;
        }
        html, body { height: 100%; margin: 0; padding: 0; background: #000000; overflow: hidden; font-family: var(--tricky-font); }
        
        #terminal-container { width: 100vw; height: 100vh; position: relative; background: #000000; }
        #terminal-container.with-bar { height: calc(100vh - 52px); }
        #terminal-container.with-tabs { padding-top: 26px; height: calc(100vh - 26px); }
        #terminal-container.with-bar.with-tabs { height: calc(100vh - 78px); }

        .term-instance { width: 100%; height: 100%; display: none; padding: 4px; box-sizing: border-box; overflow: hidden !important; }
        .term-instance.active { display: block; }

        #tab-bar {
            display: none;
            position: fixed;
            top: 0; left: 0; right: 0;
            height: 26px;
            background: #2a2a2a;
            border-bottom: 1px solid #444444;
            align-items: center;
            padding: 0 6px;
            gap: 4px;
            z-index: 1500;
        }
        .tab-item {
            background: #1e1e1e;
            color: #aaaaaa;
            font-size: 11px;
            padding: 2px 8px;
            border: 1px solid #3d3d3d;
            border-radius: 2px;
            cursor: pointer;
            display: flex;
            align-items: center;
            gap: 6px;
        }
        .tab-item.active { background: #3c3c3c; color: #ffffff; font-weight: 700; border-color: #555555; }
        .tab-item .close-btn { color: #ff5555; cursor: pointer; font-weight: bold; }
        .tab-item .close-btn:hover { color: #ff8888; }
        #add-tab-btn {
            background: #3c3c3c;
            color: #ffffff;
            border: 1px solid #555555;
            padding: 1px 6px;
            cursor: pointer;
            font-size: 11px;
            font-weight: 500;
            border-radius: 2px;
            font-family: var(--tricky-font);
        }
        #add-tab-btn:hover { background: #505050; }

        #drag-overlay {
            display: none;
            position: fixed;
            top: 0; left: 0; right: 0; bottom: 0;
            background: rgba(0, 0, 0, 0.85);
            color: #ffffff;
            font-size: 20px;
            font-weight: 700;
            justify-content: center;
            align-items: center;
            border: 2px dashed #ffffff;
            z-index: 2000;
            pointer-events: none;
        }

        #toast-container {
            position: fixed;
            top: 12px;
            right: 12px;
            z-index: 4000;
            display: flex;
            flex-direction: column;
            gap: 6px;
            pointer-events: none;
        }
        .toast-msg {
            pointer-events: auto;
            background: #1a1a1a;
            color: #ffffff;
            border: 1px solid #666666;
            padding: 6px 10px;
            font-size: 11px;
            font-family: var(--tricky-font);
            border-radius: 2px;
            box-shadow: 0 4px 12px rgba(0,0,0,0.8);
            display: flex;
            align-items: center;
            gap: 12px;
            min-width: 220px;
            justify-content: space-between;
        }
        .toast-close {
            color: #aaaaaa;
            cursor: pointer;
            font-weight: bold;
        }
        .toast-close:hover { color: #ffffff; }

        #bottom-bar {
            display: none;
            position: fixed;
            bottom: 0; left: 0; right: 0;
            height: 52px;
            background: #2a2a2a;
            color: #cccccc;
            font-size: 11px;
            border-top: 1px solid #444444;
            padding: 4px 8px;
            box-sizing: border-box;
            flex-direction: column;
            justify-content: space-between;
            z-index: 1000;
        }
        .bar-row { display: flex; align-items: center; width: 100%; gap: 8px; }
        #bottom-bar label { font-weight: 700; color: #ffffff; }
        #bottom-bar button {
            font-family: var(--tricky-font);
            font-size: 11px;
            font-weight: 500;
            background: #3c3c3c;
            color: #ffffff;
            border: 1px solid #555555;
            padding: 1px 6px;
            cursor: pointer;
            border-radius: 2px;
        }
        #bottom-bar button:hover { background: #505050; }

        #more-panel {
            display: none;
            gap: 6px;
            background: #222222;
            border: 1px solid #444444;
            padding: 4px;
            border-radius: 3px;
        }

        .vbox-stats { display: flex; align-items: center; gap: 8px; margin-left: auto; }
        .stat-badge {
            display: flex; align-items: center; gap: 5px;
            background: #1e1e1e; border: 1px solid #3d3d3d;
            padding: 1px 6px; border-radius: 3px; font-size: 10px; color: #aaaaaa;
            cursor: pointer;
            transition: border-color 0.2s, background 0.2s;
        }
        .stat-badge:hover { border-color: #888888; background: #252525; }
        .led {
            width: 7px; height: 7px; border-radius: 50%;
            background: #aaaaaa; box-shadow: 0 0 4px #aaaaaa;
            transition: background 0.3s, box-shadow 0.3s;
        }
        .led.alert { background: #ffffff; box-shadow: 0 0 5px #ffffff; }
        .bar-info { margin-left: auto; font-size: 11px; color: #777777; }

        .gtk-modal {
            display: none;
            position: fixed;
            top: 50%; left: 50%;
            transform: translate(-50%, -50%);
            width: 620px;
            max-height: 420px;
            background: #1a1a1a;
            border: 1px solid #444444;
            box-shadow: 0 0 20px rgba(0,0,0,0.8);
            z-index: 3000;
            padding: 8px 12px 12px 12px;
            color: #cccccc;
            border-radius: 3px;
        }
        .modal-header {
            display: flex;
            justify-content: flex-end;
            align-items: center;
            width: 100%;
            margin-bottom: 6px;
        }
        .modal-path-input {
            background: #111111;
            border: 1px solid #333333;
            color: #ffffff;
            font-family: var(--tricky-font);
            font-size: 11px;
            font-weight: 700;
            padding: 3px 6px;
            width: 85%;
            border-radius: 2px;
            outline: none;
        }
        .modal-path-input:focus { border-color: #777777; }
        .modal-close-btn {
            cursor: pointer;
            color: #aaaaaa;
            font-size: 11px;
            font-family: var(--tricky-font);
            margin-left: auto;
        }
        .modal-close-btn:hover { color: #ffffff; }

        .stats-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; margin-top: 8px; font-size: 11px; }
        .stats-card { background: #111111; border: 1px solid #333333; padding: 6px; border-radius: 2px; }
        .stats-card label { color: #777; display: block; font-size: 10px; }
        .stats-card span { color: #ffffff; font-weight: 700; font-size: 12px; }

        .sparkline-canvas { width: 100%; height: 110px; background: #0d0d0d; border: 1px solid #2a2a2a; border-radius: 2px; margin-top: 4px; }

        .gtk-table { width: 100%; border-collapse: collapse; font-size: 11px; }
        .gtk-table th, .gtk-table td { border: 1px solid #333333; padding: 4px 6px; text-align: left; }
        .gtk-table th { background: #2a2a2a; color: #ffffff; font-weight: 700; }
        .action-btn {
            font-family: var(--tricky-font);
            font-size: 10px;
            background: #3c3c3c;
            color: #ffffff;
            border: 1px solid #555555;
            padding: 1px 5px;
            cursor: pointer;
            border-radius: 2px;
            margin-right: 2px;
        }
        .action-btn:hover { background: #505050; }

        ::-webkit-scrollbar { width: 0px; display: none; }
    </style>
</head>
<body>
    <div id="toast-container"></div>

    <div id="tab-bar">
        <div id="tabs-list" style="display:flex; gap:4px;"></div>
        <button id="add-tab-btn" onclick="createNewTab()">[ + ]</button>
        <span class="bar-info" style="margin-left:auto; color:#666;">F2 / Shift+F1: Toggle Tabs</span>
    </div>

    <div id="drag-overlay">[DROP FILE TO UPLOAD TO WORKSPACE]</div>
    <div id="terminal-container"></div>

    <div id="bottom-bar">
        <div class="bar-row">
            <label>tricky-ssh</label>
            <div class="vbox-stats">
                <div class="stat-badge" onclick="openCpuModal()" title="Click for CPU stats & graph">
                    <span id="cpu-led" class="led"></span>
                    <span>CPU: <b id="cpu-val" style="color:#fff;">0%</b></span>
                </div>
                <div class="stat-badge" onclick="openRamModal()" title="Click for RAM stats & graph">
                    <span id="ram-led" class="led"></span>
                    <span>RAM: <b id="ram-val" style="color:#fff;">0/0 MB</b></span>
                </div>
                <div class="stat-badge" onclick="openDiskModal()" title="Click for DISK info">
                    <span id="disk-led" class="led"></span>
                    <span>DISK: <b id="disk-val" style="color:#fff;">0/0 GB</b></span>
                </div>
            </div>
        </div>

        <div class="bar-row">
            <button onclick="clearScreen()">[1] Clear</button>
            <button onclick="restartShell()">[2] Restart Shell</button>
            <button id="audio-btn" onclick="toggleAudio()">[Audio: ON]</button>
            <button onclick="downloadWorkspace()">[Download Workspace]</button>
            <button onclick="toggleMoreMenu()">[+] More</button>
            
            <div id="more-panel">
                <button onclick="showProcessesModal()">[Processes]</button>
                <button onclick="showFilesModal()">[Files]</button>
                <button onclick="takeSnapshot()">[Snapshot]</button>
                <button onclick="openDebugModal()">[DevTools/Debug]</button>
            </div>

            <button onclick="toggleMenu()">[Esc/F1] Hide</button>
            <span class="bar-info">F1: Menu | F2: WebTabs | Ctrl +/-: Font Zoom</span>
        </div>
    </div>

    <!-- CPU Stats Modal -->
    <div id="cpu-modal" class="gtk-modal">
        <div class="modal-header">
            <span class="modal-close-btn" onclick="closeModal('cpu-modal')">[x]</span>
        </div>
        <canvas id="cpu-graph" class="sparkline-canvas" width="596" height="110"></canvas>
        <div class="stats-grid">
            <div class="stats-card"><label>USAGE</label><span id="cpu-m-usage">0%</span></div>
            <div class="stats-card"><label>PEAK</label><span id="cpu-m-peak">0%</span></div>
            <div class="stats-card"><label>PHYSICAL CPUs</label><span id="cpu-m-sockets">1</span></div>
            <div class="stats-card"><label>LOGICAL CORES</label><span id="cpu-m-cores">1</span></div>
            <div class="stats-card" style="grid-column: span 2;"><label>LOAD AVG (1/5/15m)</label><span id="cpu-m-load">0.0, 0.0, 0.0</span></div>
        </div>
    </div>

    <!-- RAM Stats Modal -->
    <div id="ram-modal" class="gtk-modal">
        <div class="modal-header">
            <span class="modal-close-btn" onclick="closeModal('ram-modal')">[x]</span>
        </div>
        <canvas id="ram-graph" class="sparkline-canvas" width="596" height="110"></canvas>
        <div class="stats-grid">
            <div class="stats-card"><label>USED / TOTAL</label><span id="ram-m-used">0 / 0 MB</span></div>
            <div class="stats-card"><label>PEAK USAGE</label><span id="ram-m-peak">0 MB</span></div>
            <div class="stats-card"><label>AVAILABLE</label><span id="ram-m-avail">0 MB</span></div>
            <div class="stats-card"><label>FREE</label><span id="ram-m-free">0 MB</span></div>
        </div>
    </div>

    <!-- Disk Info Modal -->
    <div id="disk-modal" class="gtk-modal">
        <div class="modal-header">
            <span class="modal-close-btn" onclick="closeModal('disk-modal')">[x]</span>
        </div>
        <div style="overflow-y:auto; max-height:300px; margin-top:4px;">
            <table class="gtk-table">
                <thead>
                    <tr><th>MOUNT</th><th>TOTAL</th><th>USED</th><th>FREE</th><th>USAGE</th></tr>
                </thead>
                <tbody id="disk-m-body"></tbody>
            </table>
        </div>
    </div>

    <!-- Processes Modal -->
    <div id="procs-modal" class="gtk-modal">
        <div class="modal-header">
            <span class="modal-close-btn" onclick="closeProcessesModal()">[x]</span>
        </div>
        <div style="overflow-y:auto; max-height:350px;">
            <table class="gtk-table">
                <thead>
                    <tr><th>PID</th><th>USER</th><th>CPU%</th><th>MEM%</th><th>COMMAND</th><th>ACTION</th></tr>
                </thead>
                <tbody id="procs-body"></tbody>
            </table>
        </div>
    </div>

    <!-- Workspace Files Modal -->
    <div id="files-modal" class="gtk-modal">
        <div class="modal-header" style="justify-content: space-between;">
            <input type="text" id="files-path-input" class="modal-path-input" onkeydown="if(event.key==='Enter') navigateToInputPath()" />
            <span class="modal-close-btn" onclick="closeFilesModal()">[x]</span>
        </div>
        <div style="display:flex; gap:6px; margin-bottom:8px;">
            <button class="action-btn" onclick="downloadCurrentDir()">[Download Folder]</button>
            <button class="action-btn" onclick="triggerUploadToCurrentDir()">[Upload File]</button>
            <input type="file" id="explorer-file-input" style="display:none;" onchange="uploadSelectedFile(event)" />
        </div>
        <div style="overflow-y:auto; max-height:310px;">
            <table class="gtk-table">
                <thead>
                    <tr><th>NAME</th><th>TYPE</th><th>SIZE</th><th>ACTION</th></tr>
                </thead>
                <tbody id="files-body"></tbody>
            </table>
        </div>
    <!-- Debug / Devtools Modal -->
    <div id="debug-modal" class="gtk-modal">
        <div class="modal-header" style="justify-content: space-between;">
            <span class="modal-title">[tricky-ssh] DevTools / Debug</span>
            <span class="modal-close-btn" onclick="closeModal('debug-modal')">[x]</span>
        </div>
        <div style="overflow-y:auto; max-height:300px;">
            <pre id="debug-output" style="font-size:10px; line-height:1.4; color:#aaaaaa; background:#111111; padding:6px; border-radius:2px; white-space:pre-wrap; word-break:break-all;">Loading...</pre>
        </div>
        <div style="margin-top:6px; display:flex; gap:6px;">
            <button class="action-btn" onclick="openDebugModal()">[Refresh]</button>
            <button class="action-btn" onclick="closeModal('debug-modal')">[Close]</button>
        </div>
    </div>

    <script>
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

        function drawSparkline(canvasId, dataArray, maxVal, color) {
            const cvs = document.getElementById(canvasId);
            if (!cvs) return;
            const ctx = cvs.getContext('2d');
            const w = cvs.width;
            const h = cvs.height;

            ctx.clearRect(0, 0, w, h);

            ctx.strokeStyle = '#1a1a1a';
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
            grad.addColorStop(0, 'rgba(255, 255, 255, 0.25)');
            grad.addColorStop(1, 'rgba(255, 255, 255, 0.0)');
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
            drawSparkline('cpu-graph', cpuHistory, 100, '#ffffff');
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
            drawSparkline('ram-graph', ramHistory, lastStatsData.mem_total, '#ffffff');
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
                    black: '#000000', red: '#aa0000', green: '#00aa00', yellow: '#aa5500', blue: '#00aa00', magenta: '#aa00aa', cyan: '#00aaaa', white: '#aaaaaa',
                    brightBlack: '#555555', brightRed: '#ff5555', brightGreen: '#55ff55', brightYellow: '#ffff55', brightBlue: '#55ff55', brightMagenta: '#ff55ff', brightCyan: '#55ffff', brightWhite: '#ffffff'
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
                tabEl.innerHTML = `<span>Terminal ${index + 1}</span>` + 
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
        document.fonts.ready.then(() => sendResize());
        window.addEventListener('resize', () => setTimeout(sendResize, 50));

        createNewTab();

        const tabBar = document.getElementById('tab-bar');
        let tabBarOpen = false;

        function toggleTabBar() {
            tabBarOpen = !tabBarOpen;
            if (tabBarOpen) {
                tabBar.style.display = 'flex';
                terminalContainer.classList.add('with-tabs');
            } else {
                tabBar.style.display = 'none';
                terminalContainer.classList.remove('with-tabs');
            }
            setTimeout(sendResize, 50);
        }

        const bottomBar = document.getElementById('bottom-bar');
        let menuOpen = false;

        function toggleMenu() {
            menuOpen = !menuOpen;
            if (menuOpen) {
                bottomBar.style.display = 'flex';
                terminalContainer.classList.add('with-bar');
                updateStats();
            } else {
                bottomBar.style.display = 'none';
                terminalContainer.classList.remove('with-bar');
                document.getElementById('more-panel').style.display = 'none';
            }
            if (tabs[activeTabIndex]) tabs[activeTabIndex].term.focus();
            setTimeout(sendResize, 50);
        }

        function toggleMoreMenu() {
            const panel = document.getElementById('more-panel');
            panel.style.display = panel.style.display === 'flex' ? 'none' : 'flex';
        }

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

        async function openDebugModal() {
            const modal = document.getElementById('debug-modal');
            const out = document.getElementById('debug-output');
            modal.style.display = 'block';
            out.textContent = 'Loading...';
            try {
                const res = await fetch('/api/debug', { cache: 'no-store' });
                if (res.ok) {
                    out.textContent = JSON.stringify(await res.json(), null, 2);
                } else {
                    out.textContent = 'Error: HTTP ' + res.status;
                }
            } catch (e) {
                out.textContent = 'Error fetching debug info: ' + String(e);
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

            if (activeTabIndex >= 0) {
                audioEl = new Audio('/api/audio?sid=' + tabs[activeTabIndex].sid + '&t=' + Date.now());

                audioEl.onerror = handleAudioDrop;
                audioEl.onended = handleAudioDrop;
                audioEl.onstalled = handleAudioDrop;

                audioEl.play().then(() => {
                    const btn = document.getElementById('audio-btn');
                    if (btn) btn.innerText = '[Audio: ON]';
                }).catch(() => {});
            }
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

        window.addEventListener('load', initAudio);
    </script>
</body>
</html>
"""
