// In-memory stand-in for host telemetry and a process snapshot.
// Keep sample bytes, rates and timestamps in wire units. Extensions to the
// Locks envelope (per-core, network, GPU preview, process rates) are mock-only.
window.taskApi = (() => {
  'use strict';
  const GiB = 2 ** 30;
  const profiles = {
    windows: {
      ram: 32, network: '이더넷 · Intel I225-V', disk: '디스크 0 · NVMe SSD', fd: '핸들',
      names: ['Desktop Window Manager','explorer.exe','MsMpEng.exe','SearchHost.exe','System','svchost.exe','Windows Terminal','OneDrive.exe','RuntimeBroker.exe','Teams.exe','lsass.exe','conhost.exe','csrss.exe','spoolsv.exe','winlogon.exe','TextInputHost.exe','TaskHostW.exe','WmiPrvSE.exe']
    },
    darwin: {
      ram: 24, network: 'Wi-Fi · en0', disk: null, fd: 'FD',
      names: ['WindowServer','Finder','kernel_task','Spotlight','Safari','launchd','Terminal','iCloud Drive','Dock','Messages','mdworker','sharingd','loginwindow','coreaudiod','trustd','ControlCenter','cfprefsd','sysmond']
    },
    linux: {
      ram: 64, network: '이더넷 · enp3s0', disk: 'nvme0n1 · NVMe SSD', fd: 'FD',
      names: ['gnome-shell','Xwayland','containerd','tracker-miner','systemd','dbus-daemon','gnome-terminal','rsync','pipewire','firefox','sshd','zsh','journald','cupsd','systemd-logind','pulseaudio','dockerd','NetworkManager']
    }
  };
  const presets = {
    idle: { base: 3, activity: 8, io: 2 },
    build: { base: 14, activity: 81, io: 154 },
    single: { base: 4, activity: 11, io: 8 },
    swarm: { base: 12, activity: 51, io: 35 }
  };
  const roots = [
    // name, PID, PPID, MiB, relative CPU weight, command suffix
    ['ws-mcp',4108,1,328,7,'daemon serve'],
    ['claude',4612,4108,610,9,'--agent explore'],
    ['codex',4720,4108,892,12,'app-server'],
    ['agy',4876,4108,442,6,'acp'],
    ['exec · go test',5024,4108,1050,12,'./internal/...'],
    ['exec · node',5152,4108,702,8,'build.mjs'],
    ['exec · git',5216,4108,48,1,'status --short'],
    ['Electron',3012,1,346,4,'Werkschaft'],
    ['Renderer',3088,3012,874,6,'--type=renderer'],
    ['GPU Process',3096,3012,241,2,'--type=gpu-process'],
    ['Utility',3112,3012,96,1,'--type=utility'],
    ['Crashpad',3140,3012,34,0.1,'--monitor-self'],
    ['Chrome',6212,1,893,5],
    ['Browser Helper',6312,6212,430,2],
    ['Renderer',6512,6212,732,1],
    ['Code',7092,1,783,3],
    ['Slack',7208,1,542,2],
    ['Docker',7408,1,1224,2]
  ];
  const clamp = x => Math.max(0, Math.min(100, x));
  const wave = phase => (1 + Math.sin(phase)) / 2;
  function noise(x) {
    const n = Math.sin(x * 78.233 + 5.7) * 43758.545;
    return n - Math.floor(n);
  }

  function reading(t, ts, { preset, cores, os, gpu }) {
    const { base, activity, io } = presets[preset];
    const profile = profiles[os];
    const burst = Math.pow(wave(t * .33 + 1), 1.6);
    const core_pct = Array.from({ length: cores }, (_, i) => {
      if (preset === 'single' && i === 3) return 97 + noise(t) * 3;
      const p = t + 13 * i;
      const texture = noise(p) * .31 + wave(.86 * p) * .32 + wave(.36 * t - i) * .37;
      if (preset === 'build') return clamp(base + activity * (.28 * texture + .84 * burst) + 9 * noise(p));
      const spike = Math.pow(wave(.43 * t + i * 1.4), 11);
      return clamp(base + activity * (texture + 1.02 * spike * (.45 + .75 * wave(p * .7))));
    });
    const cpu_pct = core_pct.reduce((sum, n) => sum + n, 0) / cores;
    const mem_pct = 49 + 4 * wave(t / 13) + activity / 7 + .55 * noise(t);
    const traffic = io * (burst + noise(t) * .41);
    return {
      status: 'ok', ts, cpu_pct, core_pct, user_pct: cpu_pct * (.77 + .05 * wave(t / 7)),
      mem_pct, mem_total_bytes: profile.ram * GiB,
      mem_used_bytes: Math.round(profile.ram * GiB * mem_pct / 100),
      disk_read_bps: profile.disk ? traffic * 1e6 : 0,
      disk_write_bps: profile.disk ? (traffic * .29 + noise(t + 3) * io * .39) * 1e6 : 0,
      disk_unavailable_reason: profile.disk ? '' : 'unsupported_os',
      net_rx_bps: (2 + wave(t * .38) * 9 + noise(t) * 5 + io / 4) * 1e6 / 8,
      net_tx_bps: (1 + 4 * wave(t * .43 + 1) + 2 * noise(t)) * 1e6 / 8,
      gpu_pct: gpu ? 17 + 16 * wave(t / 3) + 8 * noise(t) : null,
      vram_pct: gpu ? 36 + 6 * wave(t / 11) + noise(t) : null
    };
  }

  function snapshot(request, host, t) {
    const profile = profiles[request.os];
    const list = roots.concat(profile.names.map((name, i) =>
      [name, 164 + 84 * i, 1, 28 + noise(i) * 372, 7 / (i + 1)]));
    const weights = list.map((row, i) => {
      let weight = row[4];
      if (request.preset === 'build' && i === 4) weight = 110;
      if (request.preset === 'single' && i === 2) weight = 175;
      if (request.preset === 'idle' && i < 7) weight *= .25;
      return weight * (.81 + .38 * wave(t * .41 + i));
    });
    const sum = weights.reduce((n, x) => n + x, 0);
    const rates = host.disk_unavailable_reason ? 18e6 : host.disk_read_bps + host.disk_write_bps;
    return list.map(([name, pid, ppid, mb, , args], i) => {
      const factor = weights[i] / sum;
      const rss = Math.round((mb + wave(t * .16 + i) * 4) * 2 ** 20);
      const cpu_pct = factor * host.cpu_pct;
      const io = rates * factor * .94;
      const read = io * (.4 + .4 * wave(i + t / 6));
      return {
        name, pid, ppid, rss, cpu_pct, io_read_bps: read, io_write_bps: io - read,
        footprint: request.os === 'darwin' ? Math.round(rss * .86) : null,
        fd: Math.round((25 + mb * .47 + wave(t + i) * 4) * (request.os === 'windows' ? 3 : 1)),
        threads: Math.floor(7 + mb / 17), state: cpu_pct < .25 ? '대기' : '실행 중',
        command: [name.replace('exec · ', ''), args].filter(Boolean).join(' ')
      };
    });
  }

  // Fixture clock advances only on a sample request. A profile change rebuilds
  // the window at the same instant so comparisons also work while paused.
  let tick = 60;
  let end = Date.now();
  let series = [];
  let key;
  async function sample({ os, cores, preset, gpu = false, advance = false }) {
    if (!Object.hasOwn(profiles, os) || !Object.hasOwn(presets, preset) || ![8,16,32].includes(cores)) {
      return { status: 'error', error: '지원하지 않는 호스트 또는 부하 설정입니다.' };
    }
    const request = { os, cores, preset, gpu };
    const next = JSON.stringify(request);
    if (advance) { tick++; end += 1000; }
    if (key !== next) {
      series = Array.from({ length: 60 }, (_, i) => reading(tick - 59 + i, end - (59 - i) * 1000, request));
      key = next;
    } else if (advance) {
      series = series.slice(1).concat(reading(tick, end, request));
    }
    const local = series.at(-1);
    const { names, ...profile } = profiles[os];
    return {
      status: 'ok', scope: 'local', step_ms: 1000, collected_at: new Date(end).toISOString(),
      profile, local, series, uptime_s: 204180 + tick, daemon_pid: 4108,
      processes: snapshot(request, local, tick)
    };
  }
  return { sample };
})();
