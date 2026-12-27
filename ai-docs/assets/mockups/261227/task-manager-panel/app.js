(() => {
  'use strict';
  const $ = id => document.getElementById(id);
  const qs = selector => document.querySelector(selector);
  const paths = {
    brand:'M2 5l5 14 5-10 5 10 5-14M7 5l1 3m9-3-1 3',
    dock:'M3 4h18v16H3zM14 4v16', rail:'M3 4h18v16H3zM9 4v16',
    activity:'M2 12h5l3-9 4 18 3-9h5', chart:'M3 4v16h18M6 14l5-6 4 4 6-8',
    tree:'M3 3h6v5H3zM14 10h7v4h-7zM14 18h7v4h-7zM6 8v12h8M6 12h8',
    float:'M12 4H4v16h16v-8M13 11l8-8m-6 0h6v6',
    layers:'M2 8l10-5 10 5-10 5zM2 12l10 5 10-5M2 16l10 5 10-5',
    grid:'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
    tune:'M3 6h5m4 0h9M3 18h11m4 0h3M3 12h2m4 0h12M8 4h4v4H8zM5 10h4v4H5zM14 16h4v4h-4z',
    search:'M18 10a7.5 7.5 0 1 1-15 0 7.5 7.5 0 1 1 15 0M16 16l5 5',
    plus:'M4 12h16M12 4v16', down:'M6 9l6 6 6-6', right:'M9 6l6 6-6 6',
    folder:'M3 5h7l2 2h9v12H3z', pause:'M9 5v14m6-14v14', play:'M6 4v16l13-8z',
    chat:'M3 4h18v13H9l-6 4zM7 9h10M7 13h6', close:'M6 6l12 12M6 18L18 6',
    branch:'M6 3v12m0 0a3 3 0 1 0 .01 0M6 15c1-6 12-1 12-7m0 0a3 3 0 1 0-.01 0',
    terminal:'M4 5l7 7-7 7m9-1h7', send:'M5 11l7-7 7 7m-7-7v16',
    agent:'M12 2l9 5v10l-9 5-9-5V7zM3 7l9 5 9-5m-9 5v10',
    chip:'M5 5h14v14H5zM9 9h6v6H9zM9 2v3m6-3v3M9 19v3m6-3v3M2 9h3m-3 6h3m14-6h3m-3 6h3',
    disk:'M6 4h12l4 10v5H2v-5zM2 14h20M6 16.5h1m3 0h1',
    window:'M3 4h18v16H3zM3 9h18M6 6.5h1m3 0h1',
    expand:'M6 9l6-6 6 6M6 15l6 6 6-6', fold:'M6 3l6 6 6-6M6 21l6-6 6 6'
  };
  const icon = id => '<svg aria-hidden="true" viewBox="0 0 24 24"><path d="' + paths[id] + '"/></svg>';
  document.querySelectorAll('[data-icon]').forEach(i => i.innerHTML = icon(i.dataset.icon));
  const colors = ['#7aa2ff','#b69ef8','#e9b978','#5ecfc7','#e48aae'];
  const names = ['CPU','RAM','Disk','Network','GPU'];
  const one = x => x.toFixed(1);
  const pct = x => one(x) + '%';
  const mb = x => Math.round(x / 2**20) + ' MB';
  const gb = x => one(x / 2**30) + ' GB';
  const rate = x => one(x / 1e6) + ' MB/s';
  const net = x => one(x * 8 / 1e6) + ' Mbps';
  const io = p => p.io_read_bps + p.io_write_bps;
  const esc = text => String(text).replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;').replaceAll('"','&quot;');
  const state = { metric:0, view:'graph', projection:'iso', scope:'all', sort:'cpu', desc:true, gpu:false, paused:false };
  const expanded = new Set([4108]);
  let data, selected, daemon, children, agents, timer, generation = 0;
  const cpu = taskCharts.cpu($('chart'),$('tip'));

  $('metrics').innerHTML = names.map((name,i) =>
    '<button class="lk-m" data-metric="' + i + '"><span>' + name + '<small></small></span><strong></strong><canvas aria-hidden="true"></canvas></button>'
  ).join('');
  const cards = [...$('metrics').children];
  cards.forEach((card,i) => card.style.setProperty('--accent',colors[i]));

  function linesFor(i) {
    const values = fn => data.series.map(fn);
    const set = (fn, color = colors[i]) => ({data:values(fn),color});
    switch (i) {
      case 0: return [set(p => p.cpu_pct)];
      case 1: return [set(p => p.mem_pct)];
      case 2: return [set(p => p.disk_read_bps / 1e6),set(p => p.disk_write_bps / 1e6,colors[0])];
      case 3: return [set(p => p.net_rx_bps * 8 / 1e6),set(p => p.net_tx_bps * 8 / 1e6,colors[0])];
      case 4: return [set(p => p.gpu_pct),set(p => p.vram_pct,colors[1])];
    }
  }
  function strip() {
    const p = data.local;
    const heads = [pct(p.cpu_pct), pct(p.mem_pct), data.profile.disk ? rate(p.disk_read_bps + p.disk_write_bps) : '개별 I/O',
      net(p.net_rx_bps+p.net_tx_bps), state.gpu ? pct(p.gpu_pct) : '지원 예정'];
    $('summary').textContent = 'CPU ' + heads[0] + '　 RAM ' + heads[1];
    cards.forEach((card,i) => {
      const off = (i === 2 && !data.profile.disk) || (i === 4 && !state.gpu);
      card.setAttribute('aria-pressed',state.metric === i && state.view === 'graph');
      card.classList.toggle('off',off);
      const headline = card.querySelector('strong');
      headline.textContent = heads[i];
      if (!off && (i === 2 || i === 3)) {
        const [number, unit] = heads[i].split(' ');
        const suffix = document.createElement('small');
        suffix.textContent = unit;
        headline.replaceChildren(number + ' ', suffix);
      }
      card.querySelector('small').textContent = (off || i === 4) ? 'V2' : '';
      const canvas = card.querySelector('canvas');
      canvas.hidden = off;
      if (!off) {
        const sets = linesFor(i);
        const points = sets[0].data.map((v,k) => v + ([2,3].includes(i) ? sets[1].data[k] : 0));
        taskCharts.lines(canvas,[{data:points,color:colors[i]}], Math.max(...points,1) * 1.08,true);
      }
    });
  }

  function stats(items) {
    $('stats').innerHTML = items.map(([title,value]) => '<div><small>' + title + '</small><b>' + esc(value) + '</b></div>').join('');
  }
  function legend(items) {
    $('legend').innerHTML = items.map(([color,text]) => '<span><i></i>' + text + '</span>').join('');
    items.forEach(([color],i) => $('legend').children[i].firstChild.style.backgroundColor = color);
  }
  function graph() {
    const i = state.metric, p = data.local;
    const disabled = (i === 2 && !data.profile.disk) || (i === 4 && !state.gpu);
    const tree = state.view === 'tree';
    $('graph').hidden = tree;
    $('tree').hidden = !tree;
    if (tree || i !== 0) cpu.stop();
    if (tree) return topology();
    $('title').textContent = ['CPU','메모리','디스크','네트워크','GPU'][i];
    $('chart').hidden = disabled;
    $('chart').tabIndex = i === 0 ? 0 : -1;
    $('chart').setAttribute('aria-label', i === 0 ? '코어별 사용률 · 방향키로 코어와 시간 선택 · Esc로 해제' : names[i] + ' · 최근 60초');
    $('notice').hidden = !disabled;
    $('gpu').hidden = i !== 4;
    $('gpu').setAttribute('aria-pressed',state.gpu);
    $('composition').hidden = i !== 1;
    $('projection').hidden = $('coresLabel').hidden = $('presetLabel').hidden = i !== 0;
    $('stats').hidden = qs('.extras').hidden = disabled;
    if (disabled) {
      $('notice').innerHTML = i === 2 ?
        icon('disk') + '<b>macOS 호스트 디스크 I/O · V2 예정</b><p>호스트 전체의 읽기·쓰기 수집은 V2에서 검토합니다.<br>아래 목록에서 프로세스별 디스크 I/O를 확인할 수 있습니다.</p>' :
        icon('chip') + '<b>GPU 사용률 · V2 예정</b><p>V1에서는 GPU 정보를 수집하지 않습니다.<br>V2 미리보기로 GPU와 비디오 메모리 그래프를 확인하세요.</p>';
      return;
    }
    if (i === 0) {
      cpu.render(data.series,state.projection,state.paused);
      legend([[colors[0],'정상'],['#f2b86d','>70%'],['#ff8181','>90%']]);
      const threads = data.processes.reduce((n,p) => n+p.threads,0);
      const day = Math.floor(data.uptime_s / 86400);
      const uptime = day + '일 ' + new Date(data.uptime_s * 1000).toISOString().slice(11,19);
      stats([['전체',pct(p.cpu_pct)],['사용자 / 시스템',one(p.user_pct)+' / '+pct(p.cpu_pct-p.user_pct)],
        ['코어',p.core_pct.length],['프로세스 / 스레드',data.processes.length+' / '+threads],['가동 시간',uptime],['ws-mcp',pct(daemon.cpu_pct)]]);
      return;
    }
    const sets = linesFor(i);
    const max = [1,4].includes(i) ? 100 : Math.ceil(Math.max(...sets.flatMap(s => s.data))/8)*8;
    taskCharts.lines($('chart'),sets,max);
    if (i === 1) {
      const cache = p.mem_total_bytes * .13, swap = p.mem_total_bytes * .023;
      const used = p.mem_used_bytes-cache, free = p.mem_total_bytes-p.mem_used_bytes;
      const segments = [daemon.rss,used-daemon.rss,cache,swap,free];
      const shades = [colors[0],colors[1],'#65b5b8',colors[2],'#404654'];
      // Swap is disk-backed. Include it in the bar's combined scale only.
      $('composition').innerHTML = segments.map(() => '<span></span>').join('');
      segments.forEach((v,k) => {
        const seg = $('composition').children[k];
        seg.style.flexGrow = v;
        seg.style.background = shades[k];
        seg.title = ['ws-mcp','기타 사용 중','압축·캐시','스왑','여유'][k] + ' ' + mb(v);
      });
      legend(shades.map((color,k) => [color,['ws-mcp','사용 중','압축·캐시','스왑','여유'][k]]));
      stats([['물리 메모리',gb(p.mem_total_bytes)],['사용 중',gb(used)],['압축·캐시',gb(cache)],['스왑',gb(swap)],['여유',gb(free)],['ws-mcp',mb(daemon.rss)]]);
    } else if (i === 2) {
      legend([[colors[i],'읽기 MB/s'],[colors[0],'쓰기 MB/s']]);
      stats([['장치',data.profile.disk],['읽기',rate(p.disk_read_bps)],['쓰기',rate(p.disk_write_bps)],['최대 읽기',one(Math.max(...sets[0].data))+' MB/s']]);
    } else if (i === 3) {
      legend([[colors[i],'수신 Mbps'],[colors[0],'송신 Mbps'],[inkColor,'V1 · OS 제한으로 프로세스별 통신량 미지원']]);
      stats([['활성 인터페이스',data.profile.network],['수신',net(p.net_rx_bps)],['송신',net(p.net_tx_bps)],['링크 속도','1 Gbps']]);
    } else {
      legend([[colors[i],'GPU %'],[colors[1],'VRAM %']]);
      stats([['GPU 사용률',pct(p.gpu_pct)],['비디오 메모리',one(8*p.vram_pct/100)+' / 8 GB'],['최대 사용률',pct(Math.max(...sets[0].data))],['수집','V2 모의 데이터']]);
    }
  }
  const inkColor = '#a2a6ad';
  function topology() {
    const top = data.processes.filter(p => !agents.has(p.pid)).sort((a,b) => b.cpu_pct-a.cpu_pct).slice(0,4);
    const row = p => '<button data-jump="'+p.pid+'"><span>'+esc(p.name)+'</span><span class="load"><i></i></span><b>'+pct(p.cpu_pct)+'</b></button>';
    $('tree').innerHTML = '<h2>실시간 프로세스 트리 <small>CPU 점유율</small></h2><div class="branches"><div>' +
      row(daemon) + '<div class="children">' + children.get(daemon.pid).map(row).join('') + '</div></div><div><h3>그 외 상위 프로세스</h3>' +
      top.map(row).join('') + '</div></div>';
    $('tree').querySelectorAll('button').forEach(btn => {
      const p = data.processes.find(p => p.pid === +btn.dataset.jump);
      btn.title = p.name + ' · PID ' + p.pid + ' · ' + mb(p.rss);
      btn.querySelector('i').style.width = p.cpu_pct / data.local.cpu_pct * 100 + '%';
    });
  }

  function columns() {
    const cols = { name:'이름', pid:'PID', cpu:'CPU', rss:'메모리', disk:'디스크', fd:data.profile.fd };
    $('columns').innerHTML = Object.entries(cols).map(([key,label]) => {
      const active = state.sort === key;
      const sort = active ? state.desc ? 'descending' : 'ascending' : 'none';
      return '<th aria-sort="'+sort+'"><button data-key="'+key+'">'+label+(active ? state.desc ? ' ↓' : ' ↑' : '')+'</button></th>';
    }).join('');
    const fd = qs('[data-key="fd"]');
    fd.title = 'V1 · 프로세스별 네트워크 제한으로 '+data.profile.fd+' 수를 표시합니다.';
    fd.setAttribute('aria-label','네트워크 / '+data.profile.fd);
  }

  const heat = (value,max) => Math.min(28,Math.sqrt(value/max) * 27) + 2 + '%';
  function showDetails() {
    const p = data.processes.find(p => p.pid === selected);
    $('details').hidden = !p;
    if (!p) return;
    const detail = $('details');
    if (detail.dataset.pid !== String(p.pid)) {
      detail.dataset.pid = p.pid;
      detail.innerHTML = '<div><b>'+esc(p.name)+'</b> PID '+p.pid+'　PPID '+p.ppid+'<small>읽기 전용</small><button aria-label="상세 닫기">'+icon('close')+'</button></div><p></p><code>'+esc(p.command)+'</code>';
    }
    detail.querySelector('p').textContent = p.state+' · CPU '+pct(p.cpu_pct)+' · RSS '+mb(p.rss) +
      (p.footprint ? ' · Footprint '+mb(p.footprint) : '') + ' · '+data.profile.fd+' '+p.fd +
      ' · 읽기 '+rate(p.io_read_bps)+' · 쓰기 '+rate(p.io_write_bps);
  }

  function table() {
    const query = $('search').value.trim().toLowerCase();
    const field = p => ({ name:p.name, pid:p.pid, cpu:p.cpu_pct, rss:p.rss, disk:io(p), fd:p.fd })[state.sort];
    const compare = (a,b) => (state.desc ? -1 : 1) * (state.sort === 'name' ? field(a).localeCompare(field(b)) : field(a) - field(b)) || a.pid-b.pid;
    const roots = state.scope === 'all' ? children.get(1) : [daemon];
    const groups = roots.filter(p => children.has(p.pid));
    const allOpen = groups.every(p => expanded.has(p.pid));
    $('expand').innerHTML = icon(allOpen ? 'fold' : 'expand') + (allOpen ? '모두 접기' : '모두 펼치기');
    $('expand').disabled = !!query;
    const matches = p => p.name.toLowerCase().includes(query) || String(p.pid).includes(query);
    const visible = [];
    let total = 0;
    for (const parent of roots.slice().sort(compare)) {
      const kids = children.get(parent.pid) || [];
      const hits = matches(parent) ? kids : kids.filter(matches);
      if (!matches(parent) && !hits.length) continue;
      total += hits.length + 1;
      const open = hits.length && (query || expanded.has(parent.pid));
      visible.push({p:parent, count:hits.length, open:!!open});
      if (open) hits.slice().sort(compare).forEach(p => visible.push({p,child:true}));
    }
    $('count').textContent = total;
    $('empty').hidden = total !== 0;
    if (!visible.some(({p}) => p.pid === selected)) selected = null;
    // Reuse keyed rows for the bounded fixture. Only move nodes when sorting changes order.
    const body = $('rows');
    const old = new Map([...body.children].map(row => [+row.dataset.pid,row]));
    visible.forEach(({p,count,open,child},idx) => {
      const row = old.get(p.pid) || document.createElement('tr');
      old.delete(p.pid);
      row.dataset.pid = p.pid;
      row.className = (child ? 'child ' : '') + (selected === p.pid ? 'selected' : '');
      const signature = [p.name,count,open,!!query].join('/');
      if (row.dataset.key !== signature) {
        row.dataset.key = signature;
        const twist = count ? '<button class="twist" aria-expanded="'+open+'" aria-label="'+esc(p.name)+' 그룹" '+(query ? 'disabled' : '')+'>'+icon(open ? 'down':'right')+'</button>' : '<span class="indent"></span>';
        const glyph = p.pid === daemon.pid ? 'activity' : agents.has(p.pid) ? p.name.startsWith('exec') ? 'terminal':'agent' : 'window';
        row.innerHTML = '<td><div>'+twist+'<button class="name" title="'+esc(p.name)+'"><i class="'+glyph+'">'+icon(glyph)+'</i><span>'+esc(p.name)+'</span>'+(count?' ('+count+')':'')+'</button></div></td><td>'+p.pid+'</td><td></td><td></td><td></td><td></td>';
      }
      const cells = [pct(p.cpu_pct), mb(p.rss), rate(io(p)), p.fd];
      const intensities = [heat(p.cpu_pct,7),heat(p.rss,1.25e9),heat(io(p),9e6),heat(p.fd,1800)];
      cells.forEach((v,k) => {
        const cell = row.cells[k+2];
        cell.textContent = v;
        cell.style.setProperty('--heat',intensities[k]);
      });
      if (body.children[idx] !== row) body.insertBefore(row,body.children[idx] || null);
    });
    old.forEach(row => row.remove());
    showDetails();
  }

  function paint() {
    if (!data) return;
    strip();
    graph();
  }

  async function refresh(advance = false) {
    const id = ++generation;
    clearTimeout(timer);
    try {
      const result = await taskApi.sample({
        os:$('os').value, cores:+$('cores').value, preset:$('preset').value, gpu:state.gpu, advance
      });
      if (id !== generation) return;
      if (result.status !== 'ok') throw new Error(result.error);
      data = result;
      daemon = data.processes.find(p => p.pid === data.daemon_pid);
      children = new Map();
      for (const proc of data.processes) {
        if (!children.has(proc.ppid)) children.set(proc.ppid,[]);
        children.get(proc.ppid).push(proc);
      }
      agents = new Set([daemon.pid,...children.get(daemon.pid).map(p => p.pid)]);
      $('status').hidden = true;
      if (!advance) columns();
      paint();
      table();
      if (!state.paused && !document.hidden) timer = setTimeout(() => refresh(true),data.step_ms);
    } catch (error) {
      if (id !== generation) return;
      $('status').hidden = false;
      $('status').innerHTML = '샘플을 불러올 수 없습니다. <button>다시 시도</button>';
      $('status').querySelector('button').onclick = () => refresh();
      console.error(error);
    }
  }
  function setGroup(key,value) {
    state[key] = value;
    for (const btn of $(key).children) btn.setAttribute('aria-pressed',btn.dataset[key] === value);
  }
  for (const key of ['view','projection','scope']) {
    $(key).onclick = event => {
      const btn = event.target.closest('button');
      if (!btn) return;
      setGroup(key,btn.dataset[key]);
      if (key === 'scope') { qs('.scroll').scrollTop = 0; table(); }
      else paint();
    };
  }
  $('metrics').onclick = e => {
    const card = e.target.closest('button');
    if (!card) return;
    state.metric = +card.dataset.metric;
    setGroup('view','graph');
    paint();
  };
  $('gpu').onclick = () => { state.gpu = !state.gpu; refresh(); };
  for (const element of ['cores','preset','os']) {
    $(element).onchange = () => {
      if (element === 'os') { selected = null; $('search').value = ''; }
      refresh();
    };
  }
  $('pause').onclick = () => {
    state.paused = !state.paused;
    $('pause').classList.toggle('paused',state.paused);
    $('pause').title = state.paused ? '다시 시작' : '일시 정지';
    $('pause').setAttribute('aria-label',$('pause').title);
    $('live').textContent = state.paused ? '재개' : '실시간';
    $('pause').lastElementChild.innerHTML = icon(state.paused ? 'play':'pause');
    refresh();
  };
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) clearTimeout(timer);
    else refresh();
  });
  $('columns').onclick = e => {
    const key = e.target.closest('button')?.dataset.key;
    if (!key) return;
    state.desc = state.sort === key ? !state.desc : !['name','pid'].includes(key);
    state.sort = key;
    columns();
    table();
    qs('.scroll').scrollTop = 0;
    qs('[data-key="'+key+'"]').focus({preventScroll:true});
  };
  $('expand').onclick = () => {
    const relevant = [...children.keys()].filter(id => id !== 1 && (state.scope === 'all' || agents.has(id)));
    const opening = !relevant.every(id => expanded.has(id));
    relevant.forEach(id => opening ? expanded.add(id) : expanded.delete(id));
    table();
  };
  $('search').oninput = () => { qs('.scroll').scrollTop = 0; table(); };
  $('rows').onclick = e => {
    const row = e.target.closest('tr');
    if (!row) return;
    const pid = +row.dataset.pid;
    if (e.target.closest('.twist')) {
      expanded.has(pid) ? expanded.delete(pid) : expanded.add(pid);
      table();
      row.querySelector('.twist').focus({preventScroll:true});
      return;
    }
    selected = selected === pid ? null : pid;
    table();
    if (selected) row.scrollIntoView({block:'nearest'});
  };
  $('details').onclick = e => {
    if (e.target.closest('button')) { selected = null; table(); }
  };
  $('tree').onclick = e => {
    const btn = e.target.closest('button');
    if (!btn) return;
    selected = +btn.dataset.jump;
    expanded.add(data.processes.find(p => p.pid === selected).ppid);
    setGroup('scope','all');
    $('search').value = '';
    table();
    qs('tr[data-pid="'+selected+'"]').scrollIntoView({block:'center'});
  };
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape' && selected) { selected = null; table(); }
  });

  // Both gallery and drawer own the same sheet at different times.
  const body = qs('.dbody'), drawer = $('ecdrawer'), sheet = $('tasks');
  let dock = 'dock', box, ratio;
  const clamp = (x,lo,hi) => Math.max(lo, Math.min(hi,x));
  function fit() {
    if (drawer.hidden) return;
    const w = body.clientWidth, h = body.clientHeight;
    const pad = w > 560 ? 12 : 3;
    const width = clamp(box.w,Math.min(w-2*pad,390),w-2*pad);
    const height = clamp(box.h,Math.min(h-2*pad,490),h-2*pad);
    const x = clamp(box.x,pad,w-width-pad), y = clamp(box.y,pad,h-height-pad);
    Object.assign(drawer.style,{left:x+'px',top:y+'px',width:width+'px',height:height+'px'});
  }
  function switchHost() {
    const mode = $('mode').value;
    const floating = mode === 'float';
    if (!floating) dock = mode;
    body.dataset.mode = mode;
    if (!box && floating) box = {w:600,h:body.clientHeight-64,x:body.clientWidth-646,y:24};
    $('bgal').hidden = floating;
    drawer.hidden = !floating;
    qs(floating ? '.ec-float-host' : '.gal-viewport').append(sheet);
    $('pop').innerHTML = icon(floating ? 'dock':'float');
    $('pop').title = floating ? '우측 컬럼에 도킹' : '플로팅 드로어로 분리';
    $('pop').setAttribute('aria-label',$('pop').title);
    fit();
  }
  // Keep the full descriptions in the menu on desktop and in tooltips at any width.
  const narrow = matchMedia('(max-width: 510px)');
  const modes = [...$('mode').options].map(option => option.textContent);
  const compactModes = ['우측 도킹 540px', '플로팅 드로어', '넓은 패널 720px'];
  function modeLabels() {
    [...$('mode').options].forEach((option, i) => {
      option.title = modes[i];
      option.textContent = narrow.matches ? compactModes[i] : modes[i];
    });
  }
  narrow.addEventListener('change', modeLabels);
  modeLabels();
  $('mode').onchange = switchHost;
  $('pop').onclick = () => { $('mode').value = drawer.hidden ? 'float' : dock; switchHost(); };

  function drag(node,onStart) {
    node.addEventListener('pointerdown', e => {
      if (e.button !== 0) return;
      const move = onStart(e);
      if (!move) return;
      e.preventDefault();
      node.setPointerCapture(e.pointerId);
      node.onpointermove = evt => move(evt.clientX-e.clientX,evt.clientY-e.clientY);
      node.onlostpointercapture = () => { node.onpointermove = null; };
    });
  }
  function visibleBox() {
    return {x:drawer.offsetLeft,y:drawer.offsetTop,w:drawer.offsetWidth,h:drawer.offsetHeight};
  }
  drag(qs('.bc-hd'),e => {
    if (drawer.hidden || e.target.closest('button')) return;
    const b = visibleBox();
    return (x,y) => { box = {...b,x:b.x+x,y:b.y+y}; fit(); };
  });
  drag($('size'),() => {
    const b = visibleBox();
    return (x,y) => { box = {...b,w:b.w+x,h:b.h+y}; fit(); };
  });
  $('size').onkeydown = e => {
    if (!e.key.startsWith('Arrow')) return;
    e.preventDefault();
    box = visibleBox();
    box.w += 12*((e.key === 'ArrowRight')-(e.key === 'ArrowLeft'));
    box.h += 12*((e.key === 'ArrowDown')-(e.key === 'ArrowUp'));
    fit();
  };
  function split(proposed) {
    const h = qs('.bc-body').clientHeight;
    if (!h) return;
    const min = Math.min(sheet.clientWidth <= 465 ? 352 : 310, h * .62);
    const max = Math.max(min,h-165);
    if (proposed != null) ratio = clamp(proposed,min,max) / h;
    const px = Math.round(clamp(ratio ? h*ratio : Math.min(610,h*.56),min,max));
    $('performance').style.height = px + 'px';
    $('split').setAttribute('aria-valuemin',Math.round(min));
    $('split').setAttribute('aria-valuemax',Math.round(max));
    $('split').setAttribute('aria-valuenow',px);
  }
  drag($('split'), () => {
    const h = $('performance').offsetHeight;
    return (_,dy) => split(h+dy);
  });
  $('split').ondblclick = () => { ratio = null; split(); };
  $('split').onkeydown = e => {
    if (!['ArrowDown','ArrowUp'].includes(e.key)) return;
    e.preventDefault();
    split($('performance').offsetHeight + (e.key === 'ArrowDown' ? 14 : -14));
  };
  new ResizeObserver(fit).observe(body);
  new ResizeObserver(() => split()).observe(qs('.bc-body'));
  const observer = new ResizeObserver(paint);
  observer.observe(qs('.plot'));
  observer.observe($('metrics'));
  switchHost();
  split();
  refresh();
})();
