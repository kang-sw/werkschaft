// Canvas 2D renderer shared by CPU history, grid, and ordinary line charts.
window.taskCharts = (() => {
  'use strict';
  const ink = '#a2a6ad';
  const grid = 'rgba(165,191,235,.13)';
  const blue = '#7aa2ff', teal = '#54dbc9', amber = '#f2b86d', coral = '#ff8181';
  const pad = x => String(x).padStart(2, '0');
  const clamp = (x, min, max) => Math.max(min, Math.min(max, x));

  function surface(canvas) {
    const { width: w, height: h } = canvas.getBoundingClientRect();
    const scale = window.devicePixelRatio || 1;
    const width = Math.round(w * scale), height = Math.round(h * scale);
    if (canvas.width !== width || canvas.height !== height) {
      canvas.width = width;
      canvas.height = height;
    }
    const ctx = canvas.getContext('2d');
    ctx.setTransform(scale, 0, 0, scale, 0, 0);
    ctx.clearRect(0, 0, w, h);
    ctx.font = '10px system-ui, sans-serif';
    ctx.textBaseline = 'middle';
    ctx.lineJoin = ctx.lineCap = 'round';
    return { ctx, w, h };
  }

  function line(ctx, a, b, color = grid) {
    ctx.beginPath();
    ctx.moveTo(...a);
    ctx.lineTo(...b);
    ctx.lineWidth = 1;
    ctx.strokeStyle = color;
    ctx.stroke();
  }

  function label(ctx, text, x, y, align = 'left', color = ink) {
    ctx.fillStyle = color;
    ctx.textAlign = align;
    ctx.fillText(text, x, y);
  }

  function trace(ctx, points, color, fill, baseline, weight) {
    const path = new Path2D();
    points.forEach(([x,y], i) => i ? path.lineTo(x,y) : path.moveTo(x,y));
    if (fill) {
      const area = new Path2D(path);
      area.lineTo(...baseline.at(-1));
      area.lineTo(...baseline[0]);
      area.closePath();
      ctx.fillStyle = fill;
      ctx.fill(area);
    }
    ctx.lineWidth = weight;
    ctx.strokeStyle = color;
    ctx.stroke(path);
    return path;
  }

  function lines(canvas, sets, max, mini = false) {
    const { ctx, w, h } = surface(canvas);
    if (w < 2 || h < 2) return;
    const x = mini ? 1 : 35, end = w - (mini ? 1 : 16);
    const top = mini ? 2 : 16, base = h - (mini ? 1 : 24);
    if (!mini) {
      for (let i = 0; i <= 4; i++) {
        const y = base - (base - top) * i / 4;
        line(ctx, [x,y], [end,y]);
        label(ctx, String(max * i / 4), x - 7, y, 'right');
      }
      for (let i = 0; i <= 6; i++) {
        const px = x + (end - x) * i / 6;
        line(ctx, [px,top], [px,base]);
        if (i % 2 === 0) label(ctx, i === 6 ? '현재' : (60 - i * 10) + '초 전', px, base + 13, 'center');
      }
    }
    sets.forEach(({ data, color }) => {
      const points = data.map((value,i) => [
        x + (end - x) * i / (data.length - 1),
        base - (base - top) * value / max
      ]);
      const wash = ctx.createLinearGradient(0,top,0,base);
      wash.addColorStop(0,color + '55');
      wash.addColorStop(1,color + '06');
      trace(ctx, points, color, wash, [[x,base],[end,base]], mini ? 1.25 : 1.8);
    });
  }

  function cpu(canvas, tip, hud) {
    let series, previous, mode, hover, pin, geometry = [], frame, start;
    let alpha = [], last = 0, paused = false;
    const reduce = matchMedia('(prefers-reduced-motion: reduce)');
    const focus = () => pin || hover;
    const count = () => series.at(-1).core_pct.length;

    function layout(ctx, w, h) {
      const n = count();
      if (mode === 'grid') {
        const cols = n === 32 ? 8 : 4;
        // Keep all histories the same size. Use the space under the HUD for total load.
        const gutter = hud.offsetWidth + 8;
        const rows = n / cols, cw = (w - 8 - gutter) / cols, ch = (h - 6) / rows;
        const total = series.at(-1).cpu_pct;
        const center = w - gutter / 2, base = h - 24, bar = base - 41;
        ctx.fillStyle = grid;
        ctx.fillRect(center - 6,41,12,bar);
        ctx.fillStyle = colorFor(total);
        ctx.fillRect(center - 6,base,12,-bar * total / 100);
        label(ctx,Math.round(total) + '%',center,h - 12,'center',colorFor(total));
        return Array.from({length:n}, (_,i) => {
          const x = 7 + cw * (i % cols), y = 3 + ch * Math.floor(i / cols);
          const base = y + ch - 5, height = Math.max(10, ch - 21);
          const value = series.at(-1).core_pct[i];
          ctx.fillStyle = 'rgba(179,198,238,.05)';
          ctx.beginPath();
          ctx.roundRect(x - 1,y,cw - 4,ch - 3,5);
          ctx.fill();
          label(ctx, pad(i + 1), x + 3, y + 9);
          if (cw >= 56) label(ctx, Math.round(value) + '%', x + cw - 9, y + 9, 'right', colorFor(value));
          return { x, y:base, dx:cw - 8, dy:0, height, top:y };
        });
      }

      // Time runs down-right. Core number increases up-right, away from the eye.
      const depthX = w * .245, depthY = (h - 40) * .45;
      // At 100% the back ridge starts at y=16. Slope it below the HUD at its right edge.
      const dx = w - depthX - 84, dy = Math.max(22,(h - 40) * .15);
      const height = h - 40 - depthY - dy;
      const rows = Array.from({length:n}, (_,i) => ({
        x: 40 + depthX * i / (n - 1), y: h - 24 - dy - depthY * i / (n - 1),
        dx, dy, height
      }));
      const first = rows[0], back = rows.at(-1);
      for (const value of [0, 50, 100]) {
        const y = first.y - value / 100 * height;
        label(ctx, value + '%', 32, y, 'right');
        line(ctx, [first.x,y], [back.x,y - depthY]);
        line(ctx, [back.x,y - depthY], [back.x+dx,y-depthY+dy]);
      }
      line(ctx, [first.x,first.y], [first.x,first.y-height]);
      line(ctx, [back.x,back.y], [back.x,back.y-height]);
      for (let i = 0; i <= 12; i++) {
        const x = first.x + dx * i / 12, y = first.y + dy * i / 12;
        line(ctx, [x,y], [x+depthX,y-depthY]);
        if (i % 3 === 0) label(ctx, i === 12 ? '현재' : (60 - 5 * i) + '초 전', x, y + 13, 'center');
      }
      rows.forEach(({x,y},i) => {
        line(ctx, [x,y], [x+dx,y+dy]);
        const selected = focus()?.i;
        const show = i === 0 || (i+1) % (depthY < 56 ? n/2 : n/4) === 0;
        if (i === selected || (show && (selected == null || Math.abs(i-selected)*depthY/(n-1) > 11))) {
          label(ctx, 'C' + pad(i+1), x+dx+9, y+dy, 'left', i === selected ? teal : ink);
        }
      });
      return rows;
    }

    function colorFor(value) {
      return value > 90 ? coral : value > 70 ? amber : value > 40 ? teal : blue;
    }

    function draw(now) {
      frame = 0;
      if (!series || !canvas.clientWidth) return;
      const {ctx,w,h} = surface(canvas);
      geometry = layout(ctx,w,h);
      const slide = previous && !reduce.matches && !paused ? clamp((now-start)/520, 0, 1) : 1;
      const active = focus();
      const fade = reduce.matches ? 1 : Math.min(1, (now-last) / 95);
      last = now;
      let moving = slide < 1;
      const n = count();
      for (let i = n-1; i >= 0; i--) {
        const row = geometry[i];
        const {x,y,dx,dy,height} = row;
        const target = !active || active.i === i ? 1 : .28;
        const old = alpha[i] ?? 1;
        alpha[i] = Math.abs(old-target) < .01 ? target : old + (target-old)*fade;
        if (alpha[i] !== target) moving = true;
        ctx.globalAlpha = alpha[i];
        // Shift the window at sub-sample resolution. The two edge points
        // interpolate so a cliff moves horizontally without changing shape.
        const values = series.map(p => p.core_pct[i]);
        const point = (k,v) => [x + dx*k/59, y + dy*k/59 - v*height/100];
        const points = values.map((v,k) => point(k,v));
        if (slide < 1) {
          const a = previous.core_pct[i], b = values[0];
          points[0] = point(0, a + (b-a)*slide);
          for (let k = 0; k < 59; k++) points[k+1] = point(k+1-slide,values[k]);
          points.push(point(59,values[58] + (values[59]-values[58])*slide));
        }
        row.points = points;
        const ridge = ctx.createLinearGradient(x,y,x+height*dy/dx,y-height);
        // Offset both axes along the ridge normal to keep thresholds parallel to the floor.
        const scale = 1 / (1 + (dy/dx)**2);
        const fill = ctx.createLinearGradient(x,y,x+height*dy/dx,y-height);
        const selected = i === active?.i;
        for (const [at,color] of [[0,'#5288fd'],[.36,'#68b9ff'],[.67,teal],[.70,teal],[.705,amber],[.90,amber],[.905,coral],[1,coral]]) {
          ridge.addColorStop(at * scale, color);
          fill.addColorStop(at * scale, color + (at === 0 ? '08' : selected ? '95' : n > 8 ? '33' : '59'));
        }
        const path = trace(ctx,points,ridge,fill,[[x,y],[x+dx,y+dy]],selected ? 2.5 : n > 8 ? 1.1 : 1.6);
        ctx.globalAlpha *= selected ? .25 : .105;
        ctx.lineWidth = selected ? 7 : 4;
        ctx.stroke(path);
        ctx.globalAlpha = 1;
      }
      tip.hidden = !active;
      if (active) {
        const {i,k} = active;
        const row = geometry[i], pct = series[k].core_pct[i];
        const [px,py] = row.points[slide < 1 ? k + 1 : k];
        line(ctx,[px,py],[px,row.y + row.dy*k/59],ink);
        ctx.fillStyle = colorFor(pct);
        ctx.beginPath();
        ctx.arc(px,py,3.5,0,Math.PI*2);
        ctx.fill();
        const peak = Math.max(...series.map(p => p.core_pct[i]));
        tip.textContent = 'Core ' + pad(i+1) + ' · ' + pct.toFixed(1) + '% · 최대 ' + Math.round(peak) + '% · t-' + (59-k) + 's' + (pin ? ' · 고정' : '');
        const left = clamp(px - tip.offsetWidth/2,4,w-tip.offsetWidth-4);
        const top = left + tip.offsetWidth > hud.offsetLeft - 4 ? hud.offsetTop + hud.offsetHeight + 4 : 4;
        const above = py - tip.offsetHeight - 7;
        tip.style.left = left + 'px';
        tip.style.top = clamp(above < top ? py + 8 : above,top,h-tip.offsetHeight-4) + 'px';
      }
      if (moving) schedule();
    }

    function schedule() {
      if (!frame) frame = requestAnimationFrame(draw);
    }

    function hit(event) {
      const rect = canvas.getBoundingClientRect();
      const px = event.clientX - rect.left, py = event.clientY - rect.top;
      let found, closest = Infinity;
      geometry.forEach(({x,y,dx,dy,top,points},i) => {
        if (px < x - 5 || px > x+dx+7) return;
        const k = clamp(Math.round((px-x) / dx * 59), 0, 59);
        const d = Math.abs(py - points[k][1]);
        if (mode === 'grid' ? py >= top && py <= y+4 : d < closest && py <= y + dy*k/59 + 10 && py >= points[k][1]-16) {
          closest = d;
          found = {i,k};
        }
      });
      return found;
    }
    canvas.addEventListener('pointermove', e => {
      if (!series || pin) return;
      hover = hit(e);
      schedule();
    });
    canvas.addEventListener('pointerleave', () => {
      if (!series) return;
      hover = null;
      schedule();
    });
    canvas.addEventListener('click', e => {
      if (!series) return;
      const next = hit(e);
      pin = pin && next?.i === pin.i ? null : next;
      hover = null;
      schedule();
    });
    canvas.addEventListener('keydown', e => {
      if (!series || !['ArrowUp','ArrowDown','ArrowLeft','ArrowRight','Escape'].includes(e.key)) return;
      e.preventDefault();
      const {i,k} = focus() || {i:0,k:59};
      pin = e.key === 'Escape' ? null : {
        i:clamp(i + (e.key === 'ArrowUp') - (e.key === 'ArrowDown'),0,count()-1),
        k:clamp(k + (e.key === 'ArrowRight') - (e.key === 'ArrowLeft'),0,59)
      };
      hover = null;
      schedule();
    });

    return {
      stop() {
        cancelAnimationFrame(frame);
        frame = 0;
        series = hover = pin = previous = null;
        tip.hidden = true;
        geometry = [];
      },
      render(next, projection, frozen) {
        if (series && count() !== next[0].core_pct.length) this.stop();
        if (next !== series) {
          previous = series?.[1] === next[0] ? series[0] : null;
          start = performance.now();
        }
        series = next;
        mode = projection;
        paused = frozen;
        schedule();
      }
    };
  }
  return { cpu, lines };
})();
