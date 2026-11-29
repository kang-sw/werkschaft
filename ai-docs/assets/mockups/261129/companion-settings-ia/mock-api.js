(function (global) {
  "use strict";

  // Clean in-memory fixture store simulating the Werkschaft Daemon Companion API.
  var store = {
    settings: {
      companion_enabled: true,
      companion_director: "agent", // "rules" | "agent"
      companion_agent_cooldown_seconds: 18,
      companion_agent_hourly_cap: 30,
      companion_body_tier: "small",
      companion_work_tier: "auto",
      companion_pack: "luna-studio",
      companion_sources: [
        "https://github.com/werkschaft/companion-packs"
      ],
      companion_soul: "default",
      companion_soul_dir: "~/.ws/companion-soul"
    },

    resolvedAgents: {
      auto: {
        body: { available: true, harness: "codex", model: "gpt-5-mini", effort: "low" },
        work: { available: true, harness: "claude", model: "claude-sonnet-4", effort: "medium" }
      },
      small: { available: true, harness: "codex", model: "gpt-5-mini", effort: "low" },
      medium: { available: true, harness: "claude", model: "claude-sonnet-4", effort: "medium" },
      large: { available: true, harness: "claude", model: "claude-opus-4", effort: "high" }
    },

    packs: [
      {
        id: "luna-studio",
        name: "루나 (Luna)",
        version: "1.4.2",
        author: "studio-k",
        renderer: "vrm",
        origin: { kind: "local", source: "luna-v1.4.vrm" }
      },
      {
        id: "werkschaft-chan",
        name: "베르크샤프트 (Werkschaft)",
        version: "2.1.0",
        author: "Werkschaft Official",
        renderer: "vrm",
        origin: { kind: "official", official: true, source: "official" }
      },
      {
        id: "coach-min",
        name: "코치 민 (Coach Min)",
        version: "1.0.3",
        author: "dev-guild",
        renderer: "vrm",
        origin: { kind: "local", source: "coach-min.vrm" }
      }
    ],

    storeCatalog: [
      {
        id: "werkschaft-chan",
        name: "베르크샤프트 (Werkschaft)",
        version: "2.1.0",
        author: "Werkschaft Official",
        description: "기본 표정 블렌드셰이프와 무대 인사 모션이 포함된 공식 아바타입니다.",
        source: "official"
      },
      {
        id: "noir-assistant",
        name: "느와르 어시스턴트",
        version: "1.3.0",
        author: "Werkschaft Official",
        description: "차분한 다크 톤 슈트와 집중 리액션 클립을 제공하는 3D VRM 팩입니다.",
        source: "official"
      },
      {
        id: "pixel-sprite-3d",
        name: "큐브 드로이드 (Droid)",
        version: "0.9.4",
        author: "community-packs",
        description: "경량 로우폴리 로봇 모델과 툴 실행 애니메이션 세트를 제공합니다.",
        source: "https://github.com/werkschaft/companion-packs"
      }
    ],

    souls: {
      default: {
        soulId: "default",
        label: "기본 (Werkschaft)",
        activePresetId: "calm-partner",
        persona: "# Persona\n- 이름: 베르크샤프트 파트너\n- 어조: 차분하고 명확한 한국어 경어체\n- 역할: 빌드·리뷰 흐름을 방해하지 않고 핵심만 짧게 알립니다.",
        profile: "# User Profile\n- 선호 언어: 한국어 (기술 용어는 원문 병기)\n- 작업 스타일: 보더리스 다크 테마, 작은 커밋 단위 선호\n- 알림 민감도: 블로커와 리뷰 완료 시점에만 집중 알림",
        shards: [
          {
            id: "sh-101",
            kind: "preference",
            machineId: "mac-studio-01",
            ts: "2026-11-28 21:14",
            content: "사용자는 대시보드 설정에서 카드 안의 카드 중첩과 불필요한 테두리를 싫어함."
          },
          {
            id: "sh-102",
            kind: "workflow",
            machineId: "mac-studio-01",
            ts: "2026-11-27 16:40",
            content: "테스트 결과는 실제 명령 실행 출력 확인 후에만 보고하는 규칙을 우선함."
          }
        ]
      },
      luna: {
        soulId: "luna",
        label: "루나",
        activePresetId: "playful-pair",
        persona: "# Persona\n- 이름: 루나 (Luna)\n- 어조: 친근하고 밝은 페어 프로그래밍 파트너\n- 특징: 테스트가 통과하면 짧게 축하 리액션을 보여줍니다.",
        profile: "# User Profile\n- 주로 프론트엔드 CSS 토큰과 인터랙션 디테일을 함께 다듬음.",
        shards: [
          {
            id: "sh-201",
            kind: "style",
            machineId: "mbp-kang",
            ts: "2026-11-26 11:05",
            content: "1500ms/900ms 길게 눌러 확인(Hold-to-confirm) 패턴을 위험 동작 기본값으로 사용."
          }
        ]
      },
      coach: {
        soulId: "coach",
        label: "코치",
        activePresetId: "code-reviewer",
        persona: "# Persona\n- 이름: 리뷰 코치\n- 어조: 간결하고 구조적인 피드백\n- 특징: 회귀 위험과 엣지 케이스를 먼저 짚습니다.",
        profile: "# User Profile\n- PR 전 자체 검증(Playwright/lint) 체크리스트를 중요하게 여김.",
        shards: []
      }
    },

    presets: [
      {
        id: "calm-partner",
        title: "차분한 파트너",
        persona: "# Persona\n- 이름: 베르크샤프트 파트너\n- 어조: 차분하고 명확한 한국어 경어체\n- 역할: 빌드·리뷰 흐름을 방해하지 않고 핵심만 짧게 알립니다."
      },
      {
        id: "code-reviewer",
        title: "코드 리뷰어",
        persona: "# Persona\n- 이름: 리뷰 코치\n- 어조: 간결하고 구조적인 피드백\n- 특징: 회귀 위험, 엣지 케이스, 테스트 누락을 먼저 짚습니다."
      },
      {
        id: "playful-pair",
        title: "유쾌한 페어",
        persona: "# Persona\n- 이름: 루나 (Luna)\n- 어조: 친근하고 활기찬 페어 프로그래밍 파트너\n- 특징: 긴 작업 중 짧은 격려와 리액션을 건넵니다."
      },
      {
        id: "concise-aide",
        title: "간결한 비서",
        persona: "# Persona\n- 이름: 미니멀 어시스턴트\n- 어조: 단문 위주 핵심 요약\n- 특징: 상태 변화가 있을 때만 한 줄로 보고합니다."
      }
    ],

    pendingApprovals: [
      {
        id: 41,
        soulId: "default",
        target: "profile.md",
        createdAt: "2026-11-29 06:58",
        findings: [
          { category: "경로 감지", sample: "/Users/kang-sw/devenv" }
        ],
        content: "주 작업 저장소(/Users/kang-sw/devenv)에서는 Go 서버 변경 시 go test ./...를 먼저 실행하는 습관이 있음."
      },
      {
        id: 42,
        soulId: "default",
        target: "shard",
        createdAt: "2026-11-29 07:12",
        findings: [
          { category: "이메일 감지", sample: "team@werkschaft.local" },
          { category: "프로젝트 정보", sample: "ws-dashboard" }
        ],
        content: "ws-dashboard 릴리스 노트 작성 시 team@werkschaft.local 검수 완료 여부를 마지막에 확인함."
      }
    ],

    episodes: [
      {
        id: 901,
        projectKey: "devenv",
        tags: ["settings-ia", "vrm"],
        createdAt: "2026-11-29 06:42",
        summary: "컴패니언 설정을 좌측 레일 3개 하위 페이지(컴패니언, 아바타 · 팩, 소울 · 메모리)로 분리하기로 결정함."
      },
      {
        id: 902,
        projectKey: "devenv",
        tags: ["hold-confirm", "ux"],
        createdAt: "2026-11-28 23:15",
        summary: "팩 삭제 및 에피소드 삭제처럼 되돌리기 어려운 동작에는 모달 대신 900ms 길게 눌러 확인을 적용함."
      },
      {
        id: 903,
        projectKey: "ws-mobile",
        tags: ["soul-sync", "sqlite"],
        createdAt: "2026-11-27 19:08",
        summary: "로컬 FTS5 에피소드는 머신 전용으로 유지하고 Portable Soul ZIP 내보내기에서는 제외함."
      },
      {
        id: 904,
        projectKey: "devenv",
        tags: ["css", "tonal"],
        createdAt: "2026-11-26 14:20",
        summary: "다크 테마 표면 계층(#141518 → #1e2024 → #25272c)에서 1px 박스 테두리 대신 톤 대비와 인셋 섀도우를 사용함."
      }
    ],

    machineId: "mac-studio-01",
    nextId: 1000
  };

  function delay(value, ms) {
    return new Promise(function (resolve) {
      setTimeout(function () {
        resolve(JSON.parse(JSON.stringify(value)));
      }, typeof ms === "number" ? ms : 40);
    });
  }

  function resolveAgent(role, tierValue) {
    var val = tierValue || "auto";
    if (val === "auto") return store.resolvedAgents.auto[role];
    return store.resolvedAgents[val] || store.resolvedAgents.small;
  }

  function getActiveSoul() {
    var id = store.settings.companion_soul || "default";
    return store.souls[id] || store.souls.default;
  }

  var AUTHORING_DOCS = {
    "manifest": {
      title: "manifest.json / pack.schema.json",
      body: JSON.stringify({
        "$schema": "https://werkschaft.dev/schemas/pack.schema.json",
        "id": "my-avatar-pack",
        "name": "커스텀 아바타",
        "version": "1.0.0",
        "renderer": "vrm",
        "entry": "model.vrm",
        "rigProfile": "humanoid-v1",
        "persona": { "name": "파트너", "voice": "차분하고 간결한 어조" }
      }, null, 2)
    },
    "guide": {
      title: "컴패니언 제작 가이드 (guide.md)",
      body: "# 컴패니언 VRM 팩 제작 가이드\n\n1. VRM 0.x 또는 1.0 표준 휴머노이드 본을 포함하세요.\n2. 번들 루트에 manifest.json과 model.vrm을 배치한 .zip을 만듭니다.\n3. 로컬 .vrm 직접 업로드 후 Control Rig Studio에서 표정·동작 클립을 고정할 수 있습니다."
    },
    "rig": {
      title: "Control Rig 안내",
      body: "# Control Rig Studio 연동 안내\n\n- 로컬에 설치된 VRM 팩만 Studio에서 클립/포즈를 직접 편집할 수 있습니다.\n- 원격 소스 팩은 업데이트 시 덮어써지므로, 수정이 필요하면 내보내기 후 로컬 팩으로 가져오세요."
    }
  };

  var api = {
    getSettings: function () {
      return delay({
        settings: store.settings,
        pendingApprovalsCount: store.pendingApprovals.length
      }, 20);
    },

    updateSetting: function (key, value) {
      store.settings[key] = value;
      return delay({ ok: true, key: key, value: value, settings: store.settings }, 30);
    },

    getAgents: function () {
      return delay({
        body: resolveAgent("body", store.settings.companion_body_tier),
        work: resolveAgent("work", store.settings.companion_work_tier),
        options: [
          { value: "auto", label: "자동 (권장)" },
          { value: "small", label: "small — codex · gpt-5-mini" },
          { value: "medium", label: "medium — claude · sonnet-4" },
          { value: "large", label: "large — claude · opus-4" }
        ]
      }, 20);
    },

    getPacks: function () {
      var configured = store.settings.companion_pack;
      var activeId = configured === "auto"
        ? (store.packs[0] ? store.packs[0].id : "")
        : configured;
      return delay({
        configured: configured,
        isAuto: configured === "auto",
        activeId: activeId,
        packs: store.packs,
        sources: store.settings.companion_sources,
        storeCatalog: store.storeCatalog.map(function (item) {
          var installed = store.packs.some(function (p) { return p.id === item.id; });
          return Object.assign({}, item, { installed: installed });
        })
      }, 25);
    },

    applyPack: function (packId) {
      store.settings.companion_pack = packId;
      return this.getPacks();
    },

    uploadVrm: function (filename) {
      var clean = String(filename || "custom-avatar.vrm").replace(/^.*[/\\]/, "");
      var stem = clean.replace(/\.vrm$/i, "").trim() || "custom-avatar";
      var slug = stem.toLowerCase().replace(/[^a-z0-9가-힣-_]+/g, "-").replace(/^-|-$/g, "") || ("vrm-" + (++store.nextId));
      var uniqueId = store.packs.some(function (p) { return p.id === slug; })
        ? slug + "-" + (++store.nextId)
        : slug;
      var newPack = {
        id: uniqueId,
        name: stem,
        version: "1.0.0",
        author: "로컬 업로드",
        renderer: "vrm",
        origin: { kind: "local", source: clean }
      };
      store.packs.unshift(newPack);
      store.settings.companion_pack = uniqueId;
      return delay({ ok: true, pack: newPack }, 60);
    },

    installStorePack: function (packId) {
      var item = store.storeCatalog.find(function (p) { return p.id === packId; });
      if (!item) return delay({ ok: false, error: "not_found" }, 20);
      if (!store.packs.some(function (p) { return p.id === packId; })) {
        store.packs.push({
          id: item.id,
          name: item.name,
          version: item.version,
          author: item.author,
          renderer: "vrm",
          origin: item.source === "official"
            ? { kind: "official", official: true, source: "official" }
            : { kind: "remote", source: item.source }
        });
      }
      return delay({ ok: true, id: packId }, 70);
    },

    uninstallPack: function (packId) {
      var idx = store.packs.findIndex(function (p) { return p.id === packId; });
      if (idx === -1) return delay({ ok: false }, 20);
      var removed = store.packs.splice(idx, 1)[0];
      if (store.settings.companion_pack === packId) {
        store.settings.companion_pack = store.packs.length ? "auto" : "";
      }
      return delay({ ok: true, removed: removed }, 40);
    },

    addSourceUrl: function (url) {
      var trimmed = String(url || "").trim();
      if (!/^https:\/\/.+/.test(trimmed)) {
        return delay({ ok: false, error: "https:// URL을 입력하세요." }, 20);
      }
      if (store.settings.companion_sources.indexOf(trimmed) !== -1) {
        return delay({ ok: false, error: "이미 추가된 소스입니다." }, 20);
      }
      store.settings.companion_sources.push(trimmed);
      return delay({ ok: true, sources: store.settings.companion_sources }, 30);
    },

    removeSourceUrl: function (url) {
      store.settings.companion_sources = store.settings.companion_sources.filter(function (s) { return s !== url; });
      return delay({ ok: true, sources: store.settings.companion_sources }, 30);
    },

    validateZipBundle: function (filename) {
      var clean = String(filename || "companion-bundle.zip");
      return delay({
        ok: true,
        filename: clean,
        packs: [
          { id: "hana-rig", name: "하나 (Hana VRM)", version: "1.1.0", author: "creator-hana" },
          { id: "soren-desk", name: "소렌 (Soren)", version: "0.8.2", author: "creator-hana" }
        ]
      }, 60);
    },

    importZipPacks: function (items) {
      var count = 0;
      (items || []).forEach(function (item) {
        if (!store.packs.some(function (p) { return p.id === item.id; })) {
          store.packs.push({
            id: item.id,
            name: item.name,
            version: item.version,
            author: item.author,
            renderer: "vrm",
            origin: { kind: "local", source: item.id + ".zip" }
          });
          count++;
        }
      });
      return delay({ ok: true, importedCount: count }, 60);
    },

    getAuthoringDoc: function (docKey) {
      return delay(AUTHORING_DOCS[docKey] || AUTHORING_DOCS.manifest, 20);
    },

    getSoulState: function () {
      var active = getActiveSoul();
      var soulList = Object.keys(store.souls).map(function (id) {
        return { id: id, label: store.souls[id].label };
      });
      return delay({
        activeSoulId: active.soulId,
        soulDir: store.settings.companion_soul_dir,
        machineId: store.machineId,
        souls: soulList,
        presets: store.presets,
        activePresetId: active.activePresetId,
        persona: active.persona,
        profile: active.profile,
        shards: active.shards,
        pendingCount: store.pendingApprovals.length
      }, 25);
    },

    switchSoul: function (soulId) {
      if (store.souls[soulId]) {
        store.settings.companion_soul = soulId;
      }
      return this.getSoulState();
    },

    createSoul: function (label) {
      var clean = String(label || "").trim();
      if (!clean) return delay({ ok: false, error: "소울 이름을 입력하세요." }, 20);
      var id = clean.toLowerCase().replace(/[^a-z0-9가-힣-_]+/g, "-").replace(/^-|-$/g, "") || ("soul-" + (++store.nextId));
      if (store.souls[id]) id = id + "-" + (++store.nextId);
      store.souls[id] = {
        soulId: id,
        label: clean,
        activePresetId: "calm-partner",
        persona: "# Persona\n- 이름: " + clean + "\n- 어조: 차분하고 명확한 한국어\n- 역할: 작업 맥락을 보조하는 파트너",
        profile: "# User Profile\n- 새 소울의 사용자 선호 메모를 입력하세요.",
        shards: []
      };
      store.settings.companion_soul = id;
      return delay({ ok: true, soulId: id, label: clean }, 40);
    },

    applyPersonaPreset: function (presetId) {
      var active = getActiveSoul();
      var preset = store.presets.find(function (p) { return p.id === presetId; });
      if (!preset) return delay({ ok: false }, 20);
      active.activePresetId = preset.id;
      active.persona = preset.persona;
      return delay({ ok: true, persona: active.persona, activePresetId: preset.id }, 30);
    },

    saveSoulDoc: function (target, content) {
      var active = getActiveSoul();
      if (target === "persona.md") {
        active.persona = content;
        active.activePresetId = "";
      } else if (target === "profile.md") {
        active.profile = content;
      }
      return delay({ ok: true, target: target }, 35);
    },

    getPendingApprovals: function () {
      return delay({
        items: store.pendingApprovals,
        count: store.pendingApprovals.length
      }, 20);
    },

    approvePending: function (id, editedContent) {
      var idx = store.pendingApprovals.findIndex(function (it) { return it.id === id; });
      if (idx === -1) return delay({ ok: false }, 20);
      var item = store.pendingApprovals.splice(idx, 1)[0];
      var active = getActiveSoul();
      active.shards.unshift({
        id: "sh-" + (++store.nextId),
        kind: item.target === "profile.md" ? "profile" : "approved",
        machineId: store.machineId,
        ts: "방금 전",
        content: typeof editedContent === "string" ? editedContent : item.content
      });
      return delay({
        ok: true,
        remainingCount: store.pendingApprovals.length
      }, 35);
    },

    rejectPending: function (id) {
      var idx = store.pendingApprovals.findIndex(function (it) { return it.id === id; });
      if (idx === -1) return delay({ ok: false }, 20);
      store.pendingApprovals.splice(idx, 1);
      return delay({
        ok: true,
        remainingCount: store.pendingApprovals.length
      }, 35);
    },

    getEpisodes: function (query, project) {
      var q = String(query || "").trim().toLocaleLowerCase();
      var proj = String(project || "").trim();
      var projectsMap = {};
      store.episodes.forEach(function (ep) {
        if (ep.projectKey) projectsMap[ep.projectKey] = true;
      });
      var filtered = store.episodes.filter(function (ep) {
        if (proj && ep.projectKey !== proj) return false;
        if (!q) return true;
        var hay = [ep.projectKey, ep.summary].concat(ep.tags || []).join(" ").toLocaleLowerCase();
        return hay.indexOf(q) !== -1;
      });
      return delay({
        episodes: filtered,
        projects: Object.keys(projectsMap).sort(),
        total: store.episodes.length
      }, 20);
    },

    deleteEpisode: function (id) {
      store.episodes = store.episodes.filter(function (ep) { return ep.id !== id; });
      return delay({ ok: true, remaining: store.episodes.length }, 30);
    },

    exportSoulZip: function () {
      var active = getActiveSoul();
      return delay({
        ok: true,
        filename: "companion-soul-" + active.soulId + ".zip",
        shardCount: active.shards.length
      }, 50);
    },

    importSoulZip: function (filename) {
      var active = getActiveSoul();
      active.shards.unshift({
        id: "sh-" + (++store.nextId),
        kind: "imported",
        machineId: "laptop-backup",
        ts: "방금 전",
        content: (filename || "soul-backup.zip") + "에서 병합된 관계 메모 1건"
      });
      return delay({
        ok: true,
        soulId: active.soulId,
        mergedCount: 1
      }, 60);
    }
  };

  global.CompanionMockApi = api;
})(window);
