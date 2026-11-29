/* Mock API & AuthInteraction SSE-like adapter for Pi v1.5.2 Native Desktop Login UI.
 * Decoupled from UI rendering so production integration can swap in real /api/account/pi/* endpoints. */
(function () {
  "use strict";

  const PROVIDERS = [
    // OAuth-only (1)
    {
      id: "openai-codex",
      name: "OpenAI Codex",
      methods: ["oauth"],
      oauthMode: "device_code",
      oauthLabel: "Sign in with ChatGPT (Codex)",
      hint: "ChatGPT Plus / Pro 계정으로 Codex OAuth 디바이스 로그인"
    },

    // OAuth + API-key (8)
    {
      id: "anthropic",
      name: "Anthropic",
      methods: ["oauth", "api_key"],
      oauthMode: "browser_callback",
      oauthSelectFirst: true,
      oauthLabel: "Sign in with Claude",
      hint: "Claude Pro/Max OAuth 또는 Anthropic API 키"
    },
    {
      id: "github-copilot",
      name: "GitHub Copilot",
      methods: ["oauth", "api_key"],
      oauthMode: "device_code",
      oauthEnterprisePrompt: true,
      oauthLabel: "Sign in with GitHub Copilot",
      hint: "GitHub 디바이스 인증 (Enterprise 도메인 지원) 또는 토큰"
    },
    {
      id: "kimi-coding",
      name: "Kimi Code",
      methods: ["oauth", "api_key"],
      oauthMode: "device_code",
      oauthLabel: "Sign in with Kimi Code",
      hint: "Kimi Code OAuth 디바이스 인증 또는 API 키"
    },
    {
      id: "meta",
      name: "Meta",
      methods: ["oauth", "api_key"],
      oauthMode: "device_code",
      oauthLabel: "Sign in with Meta",
      hint: "Meta AI OAuth 디바이스 로그인 또는 API 키"
    },
    {
      id: "openai",
      name: "OpenAI",
      methods: ["oauth", "api_key"],
      oauthMode: "browser_callback",
      oauthLabel: "Sign in with ChatGPT",
      hint: "ChatGPT 브라우저 OAuth (로컬 콜백) 또는 Platform API 키"
    },
    {
      id: "openrouter",
      name: "OpenRouter",
      methods: ["oauth", "api_key"],
      oauthMode: "browser_callback",
      oauthLabel: "Sign in with OpenRouter",
      hint: "OpenRouter PKCE 브라우저 로그인 또는 API 키"
    },
    {
      id: "radius",
      name: "Radius",
      methods: ["oauth", "api_key"],
      oauthMode: "device_code",
      oauthLabel: "Sign in with Radius",
      hint: "Radius 디바이스 인증 또는 API 키"
    },
    {
      id: "xai",
      name: "xAI",
      methods: ["oauth", "api_key"],
      oauthMode: "device_code",
      oauthLabel: "Sign in with SuperGrok or X Premium",
      hint: "SuperGrok / X Premium 디바이스 로그인 또는 xAI API 키"
    },

    // API-key-only (34)
    {
      id: "amazon-bedrock",
      name: "Amazon Bedrock",
      methods: ["api_key"],
      apiFlow: "bedrock",
      hint: "Bearer Token, AWS Profile, 또는 Ambient Credential Chain"
    },
    { id: "ant-ling", name: "Ant Ling", methods: ["api_key"], placeholder: "al-..." },
    { id: "azure", name: "Azure OpenAI", methods: ["api_key"], placeholder: "Azure API Key" },
    { id: "baseten", name: "Baseten", methods: ["api_key"], placeholder: "bt_..." },
    { id: "cerebras", name: "Cerebras", methods: ["api_key"], placeholder: "csk-..." },
    {
      id: "cloudflare-ai-gateway",
      name: "Cloudflare AI Gateway",
      methods: ["api_key"],
      apiFlow: "cloudflare_gateway",
      hint: "API Token + Account ID + Gateway ID (3단계)"
    },
    { id: "cloudflare-workers-ai", name: "Cloudflare Workers AI", methods: ["api_key"], placeholder: "cf_..." },
    { id: "deepseek", name: "DeepSeek", methods: ["api_key"], placeholder: "sk-..." },
    { id: "fireworks", name: "Fireworks AI", methods: ["api_key"], placeholder: "fw_..." },
    { id: "google", name: "Google Gemini", methods: ["api_key"], placeholder: "AIza..." },
    { id: "google-vertex", name: "Google Vertex AI", methods: ["api_key"], placeholder: "Vertex API Key / Token" },
    { id: "groq", name: "Groq", methods: ["api_key"], placeholder: "gsk_..." },
    { id: "huggingface", name: "Hugging Face", methods: ["api_key"], placeholder: "hf_..." },
    { id: "minimax", name: "MiniMax", methods: ["api_key"], placeholder: "mm_..." },
    { id: "minimax-cn", name: "MiniMax (CN)", methods: ["api_key"], placeholder: "mm_..." },
    { id: "mistral", name: "Mistral", methods: ["api_key"], placeholder: "mistral_..." },
    { id: "moonshotai", name: "Moonshot AI", methods: ["api_key"], placeholder: "sk-..." },
    { id: "moonshotai-cn", name: "Moonshot AI (CN)", methods: ["api_key"], placeholder: "sk-..." },
    { id: "nvidia", name: "NVIDIA NIM", methods: ["api_key"], placeholder: "nvapi-..." },
    { id: "opencode", name: "OpenCode", methods: ["api_key"], placeholder: "oc_..." },
    { id: "opencode-go", name: "OpenCode Go", methods: ["api_key"], placeholder: "ocg_..." },
    { id: "qwen-token-plan", name: "Qwen Token Plan", methods: ["api_key"], placeholder: "sk-..." },
    { id: "qwen-token-plan-cn", name: "Qwen Token Plan (CN)", methods: ["api_key"], placeholder: "sk-..." },
    { id: "qwen-token-plan-individual", name: "Qwen Token Plan Individual", methods: ["api_key"], placeholder: "sk-..." },
    { id: "qwen-token-plan-individual-cn", name: "Qwen Token Plan Individual (CN)", methods: ["api_key"], placeholder: "sk-..." },
    { id: "together", name: "Together AI", methods: ["api_key"], placeholder: "tgp_v1_..." },
    { id: "typesafe", name: "Typesafe", methods: ["api_key"], placeholder: "ts_..." },
    { id: "vercel-ai-gateway", name: "Vercel AI Gateway", methods: ["api_key"], placeholder: "vck_..." },
    { id: "xiaomi", name: "Xiaomi MiMo", methods: ["api_key"], placeholder: "xm_..." },
    { id: "xiaomi-token-plan-ams", name: "Xiaomi Token Plan (AMS)", methods: ["api_key"], placeholder: "xm_..." },
    { id: "xiaomi-token-plan-cn", name: "Xiaomi Token Plan (CN)", methods: ["api_key"], placeholder: "xm_..." },
    { id: "xiaomi-token-plan-sgp", name: "Xiaomi Token Plan (SGP)", methods: ["api_key"], placeholder: "xm_..." },
    { id: "zai", name: "Z.AI", methods: ["api_key"], placeholder: "zai_..." },
    { id: "zai-coding-cn", name: "Z.AI Coding (CN)", methods: ["api_key"], placeholder: "zai_..." }
  ];

  const PROVIDER_MAP = Object.create(null);
  for (const p of PROVIDERS) PROVIDER_MAP[p.id] = p;

  function clone(v) {
    return JSON.parse(JSON.stringify(v));
  }

  function createInitialState() {
    return {
      loopback_peer: true,
      pi_runtime: {
        installed: true,
        installing: false,
        version: "1.5.2",
        progress: null,
        error: ""
      },
      slots: [
        {
          id: "personal",
          label: "개인 작업용",
          active: true,
          managed: true,
          config_dir: "~/.ws/pi-slots/personal",
          providers: [
            { id: "anthropic", method: "oauth", label: "Anthropic", updated_at: "2026-11-28" },
            { id: "deepseek", method: "api_key", label: "DeepSeek", masked: "sk-••••8f2a", updated_at: "2026-11-26" },
            { id: "groq", method: "api_key", label: "Groq", masked: "gsk_••••9c11", updated_at: "2026-11-24" }
          ]
        },
        {
          id: "company-codex",
          label: "회사 / Codex",
          active: false,
          managed: true,
          config_dir: "~/.ws/pi-slots/company-codex",
          providers: [
            { id: "openai-codex", method: "oauth", label: "OpenAI Codex", updated_at: "2026-11-27" }
          ]
        }
      ]
    };
  }

  let state = createInitialState();
  let attemptSeq = 100;
  let activeAttempt = null;
  let runtimeTimers = [];

  function clearRuntimeTimers() {
    while (runtimeTimers.length) {
      window.clearTimeout(runtimeTimers.pop());
    }
  }

  function maskSecret(val) {
    const s = String(val || "").trim();
    if (!s) return "설정됨";
    if (s.length <= 6) return "••••" + s.slice(-2);
    const prefix = s.slice(0, Math.min(4, s.indexOf("-") > 0 ? s.indexOf("-") + 1 : 3));
    return prefix + "••••" + s.slice(-4);
  }

  function slugifyLabel(label) {
    const base = String(label || "")
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9가-힣]+/g, "-")
      .replace(/^-+|-+$/g, "");
    return base || "slot-" + (state.slots.length + 1);
  }

  function ensureTargetSlot(opts) {
    if (opts.slot_id) {
      const found = state.slots.find(s => s.id === opts.slot_id);
      if (found) return found;
    }
    const label = (opts.label || "").trim() || ("계정 슬롯 " + (state.slots.length + 1));
    let id = slugifyLabel(label);
    if (state.slots.some(s => s.id === id)) {
      id = id + "-" + (state.slots.length + 1);
    }
    const slot = {
      id,
      label,
      active: state.slots.length === 0,
      managed: true,
      config_dir: "~/.ws/pi-slots/" + id,
      providers: []
    };
    state.slots.push(slot);
    return slot;
  }

  function upsertProviderOnSlot(opts, detail) {
    const slot = ensureTargetSlot(opts);
    const prov = PROVIDER_MAP[opts.providerId];
    const entry = {
      id: opts.providerId,
      method: opts.method,
      label: prov ? prov.name : opts.providerId,
      masked: detail || "",
      updated_at: "2026-11-29"
    };
    const idx = slot.providers.findIndex(p => p.id === opts.providerId);
    if (idx >= 0) slot.providers[idx] = entry;
    else slot.providers.push(entry);
    return slot;
  }

  function getStatus() {
    return clone(state);
  }

  function resetDemoState() {
    clearRuntimeTimers();
    cancelAllActive();
    state = createInitialState();
    return getStatus();
  }

  function listProviders() {
    return clone(PROVIDERS);
  }

  function getProvider(id) {
    return PROVIDER_MAP[id] ? clone(PROVIDER_MAP[id]) : null;
  }

  async function switchSlot(slotId) {
    await delay(140);
    const target = state.slots.find(s => s.id === slotId);
    if (!target) throw makeError("account_slot_not_found");
    for (const s of state.slots) s.active = s.id === slotId;
    return getStatus();
  }

  async function renameSlot(slotId, label) {
    await delay(140);
    const trimmed = String(label || "").trim();
    if (!trimmed) throw makeError("invalid_slot");
    const target = state.slots.find(s => s.id === slotId);
    if (!target) throw makeError("account_slot_not_found");
    target.label = trimmed;
    return clone(target);
  }

  async function removeSlot(slotId) {
    await delay(160);
    const idx = state.slots.findIndex(s => s.id === slotId);
    if (idx < 0) throw makeError("account_slot_not_found");
    const wasActive = state.slots[idx].active;
    state.slots.splice(idx, 1);
    if (wasActive && state.slots.length > 0) {
      state.slots[0].active = true;
    }
    return getStatus();
  }

  async function logoutProvider(slotId, providerId) {
    await delay(150);
    const slot = state.slots.find(s => s.id === slotId);
    if (!slot) throw makeError("account_slot_not_found");
    slot.providers = slot.providers.filter(p => p.id !== providerId);
    return getStatus();
  }

  function installRuntime(onProgress) {
    clearRuntimeTimers();
    state.pi_runtime.installing = true;
    state.pi_runtime.error = "";
    state.pi_runtime.progress = { phase: "download", downloaded: 4 * 1024 * 1024, total: 24.8 * 1024 * 1024 };
    if (onProgress) onProgress(getStatus());

    runtimeTimers.push(window.setTimeout(() => {
      state.pi_runtime.progress = { phase: "download", downloaded: 18.4 * 1024 * 1024, total: 24.8 * 1024 * 1024 };
      if (onProgress) onProgress(getStatus());
    }, 450));

    runtimeTimers.push(window.setTimeout(() => {
      state.pi_runtime.progress = { phase: "verify_manifest", downloaded: 24.8 * 1024 * 1024, total: 24.8 * 1024 * 1024 };
      if (onProgress) onProgress(getStatus());
    }, 900));

    runtimeTimers.push(window.setTimeout(() => {
      state.pi_runtime.progress = { phase: "extract", downloaded: 0, total: 0 };
      if (onProgress) onProgress(getStatus());
    }, 1250));

    runtimeTimers.push(window.setTimeout(() => {
      state.pi_runtime.installing = false;
      state.pi_runtime.installed = true;
      state.pi_runtime.version = "1.5.2";
      state.pi_runtime.progress = null;
      if (onProgress) onProgress(getStatus());
    }, 1700));
  }

  async function uninstallRuntime() {
    clearRuntimeTimers();
    await delay(180);
    state.pi_runtime.installed = false;
    state.pi_runtime.installing = false;
    state.pi_runtime.progress = null;
    return getStatus();
  }

  function delay(ms) {
    return new Promise(resolve => window.setTimeout(resolve, ms));
  }

  function makeError(code) {
    return Object.assign(new Error(code), { code });
  }

  function cancelAllActive() {
    if (activeAttempt) {
      activeAttempt.closed = true;
      for (const tid of activeAttempt.timers) window.clearTimeout(tid);
      activeAttempt = null;
    }
  }

  /* ===== AuthInteraction SSE-like Stream Engine ===== */
  function startNativeLogin({ slot_id, label, providerId, method }, listener) {
    cancelAllActive();
    const prov = PROVIDER_MAP[providerId];
    if (!prov) throw makeError("invalid_provider");
    const chosenMethod = method || prov.methods[0];
    const attemptId = "pi-att-" + (++attemptSeq);

    const session = {
      attempt: attemptId,
      slot_id: slot_id || "",
      label: label || "",
      providerId,
      provider: prov,
      method: chosenMethod,
      step: 0,
      data: {},
      closed: false,
      timers: [],
      listener
    };
    activeAttempt = session;

    const emit = (ev) => {
      if (session.closed) return;
      if (typeof session.listener === "function") {
        session.listener(clone(ev));
      }
    };

    const schedule = (ms, fn) => {
      const tid = window.setTimeout(() => {
        if (!session.closed) fn();
      }, ms);
      session.timers.push(tid);
      return tid;
    };

    const completeSuccess = (maskedDetail) => {
      emit({
        type: "progress",
        phase: "saving",
        message: chosenMethod === "oauth"
          ? "토큰 교환 및 슬롯 auth.json 저장 중…"
          : "자격 증명 확인 및 슬롯 auth.json 저장 중…"
      });
      schedule(480, () => {
        const updatedSlot = upsertProviderOnSlot(
          { slot_id: session.slot_id, label: session.label, providerId, method: chosenMethod },
          maskedDetail
        );
        emit({
          type: "done",
          slot: clone(updatedSlot),
          providerId,
          method: chosenMethod,
          message: prov.name + " 인증이 '" + updatedSlot.label + "' 슬롯에 저장되었습니다."
        });
      });
    };

    const emitBrowserCallbackStage = () => {
      const authUrls = {
        anthropic: "https://claude.ai/oauth/authorize?client_id=pi-cli-v152&redirect_uri=http%3A%2F%2F127.0.0.1%3A54321%2Fcallback&state=7f9a2d",
        openai: "https://auth.openai.com/oauth/authorize?client_id=app_EMoamEEZ73f0CkXaXp7hrann&redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback&scope=openid%20profile%20email",
        openrouter: "https://openrouter.ai/auth?callback_url=http%3A%2F%2F127.0.0.1%3A51820%2Fcallback&code_challenge=9e4b1c"
      };
      emit({
        type: "auth_url",
        url: authUrls[providerId] || ("https://auth.example.com/oauth/" + providerId),
        openLabel: "브라우저에서 열기",
        instructions: "브라우저에서 로그인 후 접근을 허용하면 로컬 콜백으로 자동 완료됩니다."
      });
      emit({
        type: "prompt",
        id: "manual_code",
        kind: "text",
        title: "콜백 URL 또는 인증 코드 직접 붙여넣기 (선택)",
        placeholder: "http://127.0.0.1:54321/callback?code=... 또는 인증 코드",
        help: "원격 SSH/브라우저 환경이거나 자동 리디렉션이 동작하지 않을 때 붙여넣으세요.",
        allowEmpty: false,
        required: false,
        canRaceCallback: true
      });
    };

    const emitDeviceCodeStage = (enterpriseDomain) => {
      const uris = {
        "openai-codex": "https://auth.openai.com/codex/device",
        "github-copilot": enterpriseDomain
          ? ("https://" + enterpriseDomain.replace(/^https?:\/\//, "").replace(/\/+$/, "") + "/login/device")
          : "https://github.com/login/device",
        xai: "https://accounts.x.ai/device",
        "kimi-coding": "https://auth.kimi.com/device",
        meta: "https://auth.meta.com/device",
        radius: "https://auth.radius.ai/device"
      };
      const codes = {
        "openai-codex": "WDJB-MJHT",
        "github-copilot": "GH49-K2LP",
        xai: "GROK-8421",
        "kimi-coding": "KIMI-37QW",
        meta: "META-9042",
        radius: "RADI-6180"
      };
      emit({
        type: "device_code",
        userCode: codes[providerId] || "PI42-AUTH",
        verificationUri: uris[providerId] || "https://auth.example.com/device",
        expiresInSec: 900,
        instructions: "아래 인증 페이지를 연 뒤 일회용 디바이스 코드를 입력하고 승인하세요."
      });
      emit({
        type: "progress",
        phase: "polling",
        polling: true,
        message: "브라우저 승인 대기 중 · 폴링 중…"
      });
    };

    // Initial emission
    schedule(40, () => {
      if (chosenMethod === "oauth") {
        if (providerId === "anthropic") {
          emit({
            type: "prompt",
            id: "anthropic_mode",
            kind: "select",
            title: "Anthropic 인증 방식 선택",
            stepLabel: "단계 1/2",
            options: [
              {
                value: "browser",
                label: "브라우저 로그인 (로컬 콜백)",
                desc: "Claude.ai에서 로그인하면 localhost 콜백 포트로 자동 완료됩니다."
              },
              {
                value: "paste",
                label: "코드 복사 붙여넣기",
                desc: "원격 환경이거나 콜백 포트가 막혀 있을 때 인증 코드를 직접 붙여넣습니다."
              }
            ]
          });
        } else if (prov.oauthMode === "browser_callback") {
          emitBrowserCallbackStage();
        } else if (prov.oauthEnterprisePrompt) {
          emit({
            type: "prompt",
            id: "copilot_domain",
            kind: "text",
            stepLabel: "단계 1/2",
            title: "GitHub Enterprise URL/도메인",
            placeholder: "github.com 사용 시 비워두세요 (예: github.company.com)",
            help: "일반 github.com 계정은 입력란을 비워두고 계속할 수 있습니다.",
            allowEmpty: true,
            emptyCta: "github.com으로 계속",
            submitCta: "계속"
          });
        } else {
          emitDeviceCodeStage("");
        }
        return;
      }

      // API Key flows
      if (prov.apiFlow === "bedrock") {
        emit({
          type: "prompt",
          id: "bedrock_mode",
          kind: "select",
          stepLabel: "단계 1/2",
          title: "Amazon Bedrock 인증 방식 선택",
          options: [
            {
              value: "bearer",
              label: "Bearer Token",
              desc: "AWS Bedrock 장기 또는 단기 Bearer API 키를 입력합니다."
            },
            {
              value: "profile",
              label: "AWS Profile",
              desc: "~/.aws/credentials 또는 SSO 프로파일 이름을 지정합니다."
            },
            {
              value: "ambient",
              label: "Ambient Credential Chain",
              desc: "IAM 역할, EC2/ECS 메타데이터 또는 AWS_* 환경 변수를 그대로 사용합니다."
            }
          ]
        });
      } else if (prov.apiFlow === "cloudflare_gateway") {
        emit({
          type: "prompt",
          id: "cf_token",
          kind: "secret",
          stepLabel: "단계 1/3",
          title: "Cloudflare API Token 입력",
          placeholder: "cfat_...",
          help: "AI Gateway 읽기/실행 권한이 있는 Cloudflare API 토큰입니다.",
          allowEmpty: false,
          submitCta: "다음"
        });
      } else {
        emit({
          type: "prompt",
          id: "api_key",
          kind: "secret",
          title: prov.name + " API 키 입력",
          placeholder: prov.placeholder || "sk-...",
          help: "입력한 키는 이 계정 슬롯의 격리된 auth.json에만 저장됩니다.",
          allowEmpty: false,
          submitCta: "확인 후 저장"
        });
      }
    });

    return {
      attempt: attemptId,
      submit(promptId, value) {
        if (session.closed) return;
        const val = String(value == null ? "" : value).trim();

        // Anthropic OAuth mode select
        if (promptId === "anthropic_mode") {
          session.data.anthropicMode = val;
          if (val === "browser") {
            emitBrowserCallbackStage();
          } else {
            emit({
              type: "auth_url",
              url: "https://claude.ai/oauth/authorize?client_id=pi-cli-v152&code_mode=paste&state=a31c90",
              openLabel: "브라우저에서 인증 코드 받기",
              instructions: "링크를 열어 로그인한 뒤 화면에 표시된 인증 코드를 복사하세요."
            });
            emit({
              type: "prompt",
              id: "paste_code",
              kind: "text",
              stepLabel: "단계 2/2",
              title: "인증 코드 붙여넣기",
              placeholder: "여기에 인증 코드를 붙여넣으세요",
              help: "코드가 '#' 또는 파라미터를 포함해도 그대로 붙여넣을 수 있습니다.",
              allowEmpty: false,
              submitCta: "코드 제출"
            });
          }
          return;
        }

        if (promptId === "manual_code" || promptId === "paste_code") {
          if (!val) return;
          completeSuccess("");
          return;
        }

        if (promptId === "copilot_domain") {
          session.data.enterpriseDomain = val;
          emitDeviceCodeStage(val);
          return;
        }

        // Amazon Bedrock multi-step
        if (promptId === "bedrock_mode") {
          session.data.bedrockMode = val;
          emit({
            type: "info",
            id: "bedrock_docs",
            title: "Amazon Bedrock 자격 증명 안내",
            message: val === "ambient"
              ? "Ambient Credential Chain은 추가 입력 없이 실행 환경의 기본 AWS 자격 증명을 사용합니다. 필요 시 아래에 리전(예: us-east-1)만 적거나 비워두고 계속하세요."
              : (val === "profile"
                ? "로컬 AWS 설정(~/.aws/config)에 정의된 프로파일 이름을 입력하세요. 비워두면 default 프로파일을 사용합니다."
                : "Bedrock 콘솔에서 발급한 Bearer Token을 입력하세요."),
            linkLabel: "AWS Bedrock 인증 문서 열기",
            linkUrl: "https://docs.aws.amazon.com/bedrock/latest/userguide/api-keys.html"
          });
          emit({
            type: "prompt",
            id: "bedrock_secret_or_profile",
            kind: val === "bearer" ? "secret" : "text",
            stepLabel: "단계 2/2",
            title: val === "bearer"
              ? "Bedrock Bearer Token"
              : (val === "profile" ? "AWS Profile 이름" : "AWS 리전 또는 식별자 (선택)"),
            placeholder: val === "bearer"
              ? "ABSKQmVkcm9ja..."
              : (val === "profile" ? "비워두면 default 사용 (예: bedrock-prod)" : "비워두고 계속 가능 (예: us-east-1)"),
            help: val === "bearer"
              ? "토큰은 이 슬롯의 auth.json에만 저장됩니다."
              : "비워두고 '계속'을 누르면 기본 자격 증명 체인으로 연결합니다.",
            allowEmpty: val !== "bearer",
            emptyCta: "비워두고 계속",
            submitCta: "저장"
          });
          return;
        }

        if (promptId === "bedrock_secret_or_profile") {
          const mode = session.data.bedrockMode || "ambient";
          const detail = mode === "bearer"
            ? maskSecret(val)
            : (val ? (mode + ":" + val) : mode);
          completeSuccess(detail);
          return;
        }

        // Cloudflare AI Gateway 3-step
        if (promptId === "cf_token") {
          if (!val) return;
          session.data.cfToken = val;
          emit({
            type: "prompt",
            id: "cf_account",
            kind: "text",
            stepLabel: "단계 2/3",
            title: "Cloudflare Account ID",
            placeholder: "예: 9f8e7d6c5b4a3210fedcba9876543210",
            help: "Cloudflare 대시보드 URL 또는 Workers & Pages 개요에서 확인할 수 있습니다.",
            allowEmpty: false,
            submitCta: "다음"
          });
          return;
        }

        if (promptId === "cf_account") {
          if (!val) return;
          session.data.cfAccount = val;
          emit({
            type: "prompt",
            id: "cf_gateway",
            kind: "text",
            stepLabel: "단계 3/3",
            title: "AI Gateway ID",
            placeholder: "예: prod-gateway",
            help: "Cloudflare AI Gateway 목록에 등록된 게이트웨이 슬러그입니다.",
            allowEmpty: false,
            submitCta: "확인 후 저장"
          });
          return;
        }

        if (promptId === "cf_gateway") {
          if (!val) return;
          completeSuccess(val + " · " + maskSecret(session.data.cfToken));
          return;
        }

        // Simple API key
        if (promptId === "api_key") {
          if (!val) return;
          completeSuccess(maskSecret(val));
        }
      },

      simulateLocalCallback() {
        if (session.closed) return;
        emit({
          type: "prompt_cancel",
          id: "manual_code",
          reason: "localhost_callback_received",
          message: "로컬 콜백(127.0.0.1)에서 인증 코드를 수신하여 수동 입력란을 닫았습니다."
        });
        completeSuccess("");
      },

      simulateDeviceApproval() {
        if (session.closed) return;
        completeSuccess("");
      },

      simulateError(customMessage) {
        if (session.closed) return;
        emit({
          type: "error",
          code: "login_failed",
          message: customMessage || (prov.name + " 인증 중 오류가 발생했습니다 (invalid_grant 또는 연결 시간 초과). 다시 시도하거나 터미널 로그인으로 전환하세요.")
        });
      },

      cancel() {
        cancelAllActive();
      }
    };
  }

  window.PiMockApi = {
    getStatus,
    resetDemoState,
    listProviders,
    getProvider,
    switchSlot,
    renameSlot,
    removeSlot,
    logoutProvider,
    installRuntime,
    uninstallRuntime,
    startNativeLogin
  };
}());
