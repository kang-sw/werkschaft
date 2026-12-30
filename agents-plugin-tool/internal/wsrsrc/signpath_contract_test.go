package wsrsrc

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These fixtures carry executable YAML and its environment expressions, rather
// than a second implementation of the route or configuration validators.
type signPathWorkflow struct {
	Name, Route, Gate string
	RouteEnv, GateEnv map[string]string
}

func signPathEnv(t *testing.T, block string) map[string]string {
	t.Helper()
	result := map[string]string{}
	for _, line := range strings.Split(ciMappingEntry(t, block, 8, "env"), "\n")[1:] {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ": ")
		if ok {
			result[key] = strings.TrimSpace(value)
		}
	}
	return result
}

func signPathWorkflows(t *testing.T) []signPathWorkflow {
	t.Helper()
	var result []signPathWorkflow
	for _, pair := range [][2]string{{"ws-mcp-release.yml", "build"}, {"werkschaft-tauri-build.yml", "package"}} {
		job := ciWorkflowJobs(t, ciReadWorkflow(t, pair[0]))[pair[1]]
		route, gate := "Resolve the stable SignPath route", "Validate SignPath configuration"
		for name, id := range map[string]string{route: "signpath-route", gate: "signpath"} {
			if signPathField(t, ciStepBlock(t, job, name), 8, "id") != id {
				t.Fatalf("%s/%s must expose output node %s", pair[0], name, id)
			}
		}
		inline := func(name string) string {
			body := ciStepScript(t, job, name)
			body, ok := strings.CutPrefix(body, "node <<'NODE'\n")
			if !ok || !strings.Contains(body, "\nNODE") {
				t.Fatalf("%s/%s must expose its inline Node gate", pair[0], name)
			}
			body, _, _ = strings.Cut(body, "\nNODE")
			return body
		}
		result = append(result, signPathWorkflow{pair[0], inline(route), inline(gate),
			signPathEnv(t, ciStepBlock(t, job, route)), signPathEnv(t, ciStepBlock(t, job, gate))})
	}
	return result
}

func signPathNode(t *testing.T, body string, fixture any) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("SignPath workflow execution requires Node")
	}
	data, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	root := wstestutil.CanonicalTempDir(t)
	cmd := exec.Command(node, "-e", signPathJS+body)
	cmd.Stdin = strings.NewReader(string(data))
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "TMPDIR=" + root,
		"TEMP=" + root, "TMP=" + root, "XDG_CONFIG_HOME=" + root, "XDG_CACHE_HOME=" + root, "XDG_DATA_HOME=" + root}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("SignPath fixture: %v\n%s", err, output)
	}
	t.Log(strings.TrimSpace(string(output)))
}

const signPathJS = `
const assert = require('node:assert/strict');
const fs = require('node:fs'), path = require('node:path'), vm = require('node:vm');
const fixture = JSON.parse(fs.readFileSync(0, 'utf8'));
let checks = 0;
function equal(actual, expected) { assert.deepEqual(actual, expected); checks++; }
// Only expression syntax used by the inspected steps is accepted. Unknown
// names or syntax throw, so new workflow expressions require fixture support.
function expression(source, context) {
  source = source.replace(/\.([A-Za-z_][\w-]*)/g, (_, key) => '[' + JSON.stringify(key) + ']');
  const names = Object.keys(context);
  return Function(...names, 'return (' + source + ')')(...names.map(key => context[key]));
}
function value(source, context) {
  if (source.startsWith('${{') && source.endsWith('}}')) return expression(source.slice(3, -2), context);
  return source === "''" ? '' : source;
}
function environment(mapping, context) {
  return Object.fromEntries(Object.entries(mapping).map(([key, source]) => [key, String(value(source, context))]));
}
function execute(source, env) {
  const output = {}, log = [];
  const stop = {};
  let status = 0;
  const sandbox = {
    require(name) {
      equal(name, 'node:fs');
      return {
        readFileSync() { return JSON.stringify({plugin_version: '1.2.3'}); },
        appendFileSync(file, text) {
          equal(file, 'fixture-output');
          for (const line of text.trim().split('\n')) { const i = line.indexOf('='); output[line.slice(0,i)] = line.slice(i+1); }
        },
      };
    },
    process: {env: {...env, GITHUB_OUTPUT:'fixture-output'}, exit(code) { status = code; throw stop; }},
    console: {log(text) { log.push(text); }, error(text) { log.push(text); }},
  };
  try { new vm.Script(source).runInNewContext(sandbox); } catch (error) { if (error !== stop) throw error; }
  return {status, output, log:log.join('\n')};
}
`

func TestSignPathWorkflowGates(t *testing.T) {
	signPathNode(t, `
const names = ['ORGANIZATION_ID','PROJECT_SLUG','SIGNING_POLICY_SLUG','ARTIFACT_CONFIGURATION_RUNTIME','ARTIFACT_CONFIGURATION_INNER','ARTIFACT_CONFIGURATION_OUTER'];
const complete = Object.fromEntries(names.map((name, i) => ['SIGNPATH_'+name, i ? 'fixture-'+i : '12345678-1234-1234-1234-123456789abc']));
const empty = Object.fromEntries(names.map(name => ['SIGNPATH_'+name, '']));
for (const workflow of fixture) {
  const base = {...empty, SIGNPATH_STABLE_ROUTE:'true', SIGNPATH_ENABLED:'', SIGNPATH_WAIT_SECONDS:'', SIGNPATH_TOKEN_PRESENT:'false'};
  const enabled = {...complete, SIGNPATH_TOKEN_PRESENT:'true', SIGNPATH_ENABLED:'true'};
  function gate(overrides, mode, wait='300') {
    const result = execute(workflow.Gate, {...base, ...overrides});
    equal(result.status, mode === null ? 1 : 0);
    equal(result.output, mode === null ? {} : {mode, wait_seconds:wait});
    if (mode === 'disabled') assert.match(result.log, /::notice::/);
    return result;
  }
  for (const opt of ['', 'false']) {
    gate({SIGNPATH_ENABLED:opt}, 'disabled');
    gate({...enabled, SIGNPATH_ENABLED:opt}, 'disabled');
  }
  const decision = gate(enabled, 'enabled');
  assert.ok(Number(decision.output.wait_seconds)*3 < 1800);
  for (const wait of ['1', '42', '600']) gate({...enabled, SIGNPATH_WAIT_SECONDS:wait}, 'enabled', wait);
  for (const wait of ['0','601','-1','300.0','1e2','01',' 300','300\n',' ']) {
    gate({SIGNPATH_WAIT_SECONDS:wait}, null);
    gate({...enabled, SIGNPATH_WAIT_SECONDS:wait}, null);
  }
  for (const opt of ['yes','TRUE','1',' ']) gate({...enabled, SIGNPATH_ENABLED:opt}, null);
  for (const name of names) {
    for (const opt of ['', 'false', 'true']) gate({...enabled, SIGNPATH_ENABLED:opt, ['SIGNPATH_'+name]:''}, null);
    gate({...enabled, ['SIGNPATH_'+name]:'invalid value'}, null);
    gate({['SIGNPATH_'+name]:complete['SIGNPATH_'+name]}, null);
  }
  for (const token of ['false', '', 'token-value']) gate({...enabled, SIGNPATH_TOKEN_PRESENT:token}, null);
  gate({SIGNPATH_TOKEN_PRESENT:'true'}, null);
  gate({SIGNPATH_ENABLED:'true'}, null);
  gate({SIGNPATH_STABLE_ROUTE:''}, null);
  const leak = gate({...enabled, SIGNPATH_PROJECT_SLUG:'DO-NOT-LOG fixture secret'}, null);
  assert.ok(!leak.log.includes('DO-NOT-LOG'));
  gate({...enabled, SIGNPATH_STABLE_ROUTE:'false', SIGNPATH_WAIT_SECONDS:'bad'}, 'disabled');

  const reusable = workflow.Name.startsWith('werkschaft');
  const vars = {...complete, SIGNPATH_ENABLED:'true', SIGNPATH_WAIT_SECONDS:'42'};
  const inputs = {publish_tag:'v1.2.3', dry_run:false, tauri_dry_run:false, checkout_ref:'', bump_core:'', version:'1.2.3',
    ...Object.fromEntries(Object.entries(vars).map(([key,v]) => [key.toLowerCase(), key === 'SIGNPATH_ENABLED' ? true : v]))};
  const context = {vars, inputs, secrets:{SIGNPATH_API_TOKEN:'fixture-token',signpath_api_token:'fixture-token'},
    steps:{target:{outputs:{publish_tag:'v1.2.3',checkout_ref:''}},'signpath-route':{outputs:{stable:'true'}}}};
  const good = {GITHUB_EVENT_NAME:'push',GITHUB_REF:'refs/tags/v1.2.3',
    ...environment(workflow.RouteEnv, context)};
  function route(overrides, stable, fail=false) {
    const result = execute(workflow.Route, {...good, ...overrides});
    equal(result.status, fail ? 1 : 0);
    equal(result.output, fail ? {} : {stable:String(stable)});
    if (fail) return;
    const env = environment(workflow.GateEnv, {...context, steps:{...context.steps,'signpath-route':{outputs:result.output}}});
    const decision = execute(workflow.Gate, env);
    equal(decision.status, 0);
    equal(decision.output.mode, stable ? 'enabled' : 'disabled');
    // Raw credentials never enter the inline scripts, even on a stable route.
    equal(Object.values(env).includes('fixture-token'), false);
    equal(env.SIGNPATH_TOKEN_PRESENT, String(stable));
    if (!stable) {
      for (const name of names) equal(env['SIGNPATH_'+name], '');
      assert.match(decision.log, /::notice::/);
    }
  }
  route({}, true);
  route({GITHUB_EVENT_NAME:'workflow_dispatch',GITHUB_REF:'refs/heads/main'}, true);
  for (const key of ['GITHUB_REF','CHECKOUT_REF']) {
    route({[key]:'refs/heads/canary-fix'}, true);
    route({[key]:'refs/tags/v1.2.3-canary.2'}, false);
  }
  for (const overrides of [{PUBLISH_TAG:''},{PUBLISH_TAG:'v1.2.3-canary.1'},{PUBLISH_TAG:'v01.2.3'},
    {PUBLISH_TAG:'v1.2.3+build'},{GITHUB_EVENT_NAME:'pull_request'},{DRY_RUN:'true'},{BUMP_CORE:'1.2.3'}]) route(overrides, false);
  route({PUBLISH_TAG:'v1.2.4'}, false, true);
  route({EXPECTED_VERSION:'2.0.0'}, false, true);
  const dryContext = {...context,inputs:{...inputs,dry_run:true,tauri_dry_run:true}};
  equal(execute(workflow.Route, {...good,...environment(workflow.RouteEnv,dryContext)}).output, {stable:'false'});
  if (reusable) {
    // Omitted workflow_call inputs use their declared disabled/empty defaults;
    // fully configured repository vars cannot turn them into an opt-in.
    const defaults = {...inputs, ...Object.fromEntries(Object.keys(vars).map(key => [key.toLowerCase(), key === 'SIGNPATH_ENABLED' ? false : '']))};
    const env = environment(workflow.GateEnv, {...context,inputs:defaults,secrets:{signpath_api_token:''}});
    const result = execute(workflow.Gate, env);
    equal(result.status, 0); equal(result.output.mode, 'disabled');
  }
}
console.log('PASS: '+checks+' SignPath gate and environment assertions');
`, signPathWorkflows(t))
}

func TestSignPathRuntimeCommandBranches(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("runtime build command fixture requires Bash")
	}
	root := wstestutil.CanonicalTempDir(t)
	if err := os.Mkdir(filepath.Join(root, "scripts"), 0755); err != nil {
		t.Fatal(err)
	}
	ciWriteExecutable(t, filepath.Join(root, "scripts"), "build-release-assets.sh", "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$CALLS\"\nexit \"${STUB_EXIT:-0}\"\n")
	job := ciWorkflowJobs(t, ciReadWorkflow(t, "ws-mcp-release.yml"))["build"]
	script := ciStepScript(t, job, "Build release assets")
	for _, tt := range []struct{ mode, event, tag, version, fail, want string }{
		{"enabled", "push", "v1.2.3", "", "0", "v1.2.3\n--prepare-signing\n"},
		{"disabled", "push", "v1.2.3", "", "0", "v1.2.3\n"},
		{"disabled", "workflow_dispatch", "", "1.2.3", "0", "1.2.3\n"},
		{"disabled", "pull_request", "", "", "0", "\n"},
		{"", "push", "v1.2.3", "", "1", ""},
		{"enabled", "push", "v1.2.3", "", "9", "v1.2.3\n--prepare-signing\n"},
	} {
		t.Run(tt.mode+"/"+tt.event+"/"+tt.fail, func(t *testing.T) {
			calls := filepath.Join(root, "calls")
			if err := os.Remove(calls); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			cmd := exec.Command(bash, "-eo", "pipefail", "-c", script)
			cmd.Dir = root
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "TMPDIR=" + root, "CALLS=" + calls,
				"SIGNPATH_MODE=" + tt.mode, "GITHUB_EVENT_NAME=" + tt.event, "PUBLISH_TAG=" + tt.tag,
				"DISPATCH_VERSION=" + tt.version, "STUB_EXIT=" + tt.fail}
			output, err := cmd.CombinedOutput()
			if (err != nil) != (tt.fail != "0") || ciReadOptional(t, calls) != tt.want {
				t.Fatalf("commands=%q, err=%v, output=%s", ciReadOptional(t, calls), err, output)
			}
		})
	}
}

func TestSignPathRuntimeFinishScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("runtime finish fixture requires Bash")
	}
	spine, err := filepath.Abs(filepath.Join("..", "..", "scripts", "signpath-artifacts.cjs"))
	if err != nil {
		t.Fatal(err)
	}
	job := ciWorkflowJobs(t, ciReadWorkflow(t, "ws-mcp-release.yml"))["build"]
	signPathNode(t, `
const {spawnSync} = require('node:child_process');
const {layouts} = require(fixture.spine);
const root = fs.mkdtempSync(path.join(process.env.TMPDIR,'finish-'));
try {
  fs.mkdirSync(path.join(root,'scripts'));
  // The command seam is stubbed; its preceding return check is production.
  fs.writeFileSync(path.join(root,'scripts/signpath-artifacts.cjs'),
    'require('+JSON.stringify(fixture.spine)+').checkReturned(process.argv[2],process.argv[3]);');
  fs.writeFileSync(path.join(root,'scripts/build-release-assets.sh'),
    '#!/bin/sh\nprintf "%s\\n" "$@" > "$CALLS"\nexit "${STUB_EXIT:-0}"\n',{mode:0o755});
  const directory = path.join(root,'signpath-runtime-signed'), calls = path.join(root,'calls');
  for (const outcome of ['absent','missing','empty','extra','approved','finish-error']) {
    fs.rmSync(directory,{recursive:true,force:true}); fs.rmSync(calls,{force:true});
    if (outcome !== 'absent') {
      fs.mkdirSync(directory);
      for (const name of layouts.runtime) fs.writeFileSync(path.join(directory,name),'signed runtime');
      if (outcome === 'missing') fs.unlinkSync(path.join(directory,layouts.runtime[0]));
      if (outcome === 'empty') fs.writeFileSync(path.join(directory,layouts.runtime[0]),'');
      if (outcome === 'extra') fs.writeFileSync(path.join(directory,'metadata.json'),'stale');
    }
    const result = spawnSync('bash',['-eo','pipefail','-c',fixture.script],{cwd:root,
      env:{...process.env,RUNNER_TEMP:root,PUBLISH_TAG:'v1.2.3',CALLS:calls,STUB_EXIT:outcome === 'finish-error' ? '9' : '0'},encoding:'utf8'});
    assert.ifError(result.error);
    equal(result.status === 0,outcome === 'approved');
    equal(fs.existsSync(calls),['approved','finish-error'].includes(outcome));
    if (fs.existsSync(calls)) {
      const args = fs.readFileSync(calls,'utf8').split('\n');
      // Bash appends a forward slash to RUNNER_TEMP even on a Windows host.
      args[2] = path.normalize(args[2]);
      equal(args,['v1.2.3','--finish-signing',directory,'']);
    }
  }
} finally { fs.rmSync(root,{recursive:true,force:true}); }
console.log('PASS: '+checks+' runtime finish command and failure assertions');
`, map[string]string{"spine": spine, "script": ciStepScript(t, job, "Finish signed runtime assets before hashing")})
}

// signPathField reads a scalar at the exact YAML mapping level. Multiline
// upload inventories use signPathPaths below; no external YAML dependency is needed.
func signPathField(t *testing.T, block string, indent int, key string) string {
	t.Helper()
	line, _, _ := strings.Cut(strings.TrimSpace(ciMappingEntry(t, block, indent, key)), "\n")
	_, value, _ := strings.Cut(line, ":")
	return strings.TrimSpace(value)
}

func signPathPaths(t *testing.T, block string) []string {
	t.Helper()
	entry := ciMappingEntry(t, block, 10, "path")
	var paths []string
	for _, line := range strings.Split(entry, "\n")[1:] {
		if strings.TrimSpace(line) != "" {
			paths = append(paths, strings.TrimSpace(line))
		}
	}
	return paths
}

type signPathRound struct {
	Round, Condition, Upload, Action, Verify, Consumer string
	Paths                                              []string
}

func TestSignPathActionFailures(t *testing.T) {
	var rounds []signPathRound
	for _, tt := range []struct{ workflow, job, round, upload, action, verify, consumer string }{
		{"ws-mcp-release.yml", "build", "runtime", "Upload unsigned Windows runtimes", "Sign Windows runtimes", "Finish signed runtime assets before hashing", "Verify release asset checksums"},
		{"werkschaft-tauri-build.yml", "package", "inner", "Upload unsigned Windows inner artifacts", "Sign Windows inner artifacts", "Verify returned Windows inner signatures", "Package the signed Windows inner artifacts"},
		{"werkschaft-tauri-build.yml", "package", "outer", "Upload unsigned Windows outer artifacts", "Sign Windows outer artifacts", "Verify returned Windows outer signatures", "Finish Windows updater artifacts after Authenticode"},
	} {
		job := ciWorkflowJobs(t, ciReadWorkflow(t, tt.workflow))[tt.job]
		blocks := []string{ciStepBlock(t, job, tt.upload), ciStepBlock(t, job, tt.action), ciStepBlock(t, job, tt.verify), ciStepBlock(t, job, tt.consumer)}
		condition := "steps.signpath.outputs.mode == 'enabled'"
		if tt.round != "runtime" {
			condition = "runner.os == 'Windows' && " + condition
		}
		for i, block := range blocks {
			// Default success() is intentional: action failure must suppress all
			// later consumers, including artifact upload and publication jobs.
			if strings.Contains(block, "continue-on-error:") || strings.Contains(block, "always()") || strings.Contains(block, "failure()") || strings.Contains(block, "cancelled()") {
				t.Fatalf("%s bypasses failure propagation", block)
			}
			if i != 3 || tt.round != "runtime" {
				if got := signPathField(t, block, 8, "if"); got != condition {
					t.Fatalf("%s condition=%s", tt.round, got)
				}
			}
		}
		verify := ciStepScript(t, job, tt.verify)
		validator := "signpath-artifacts.cjs " + tt.round
		if !strings.Contains(verify, validator) {
			t.Fatalf("%s must validate the complete return layout before consuming it", tt.round)
		}
		if tt.round != "runtime" && (!strings.Contains(verify, "Get-AuthenticodeSignature") || !strings.Contains(verify, "'Valid'") || !strings.Contains(verify, "if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }")) {
			t.Fatal("Windows return validation must fail on invalid signatures or validator exit")
		}
		rounds = append(rounds, signPathRound{tt.round, condition, tt.upload, tt.action, tt.verify, tt.consumer, signPathPaths(t, blocks[0])})
	}
	spine, err := filepath.Abs(filepath.Join("..", "..", "scripts", "signpath-artifacts.cjs"))
	if err != nil {
		t.Fatal(err)
	}
	signPathNode(t, `
const {layouts,checkReturned} = require(fixture.spine);
const root = fs.mkdtempSync(path.join(process.env.TMPDIR, 'returns-'));
try {
  for (const round of fixture.rounds) {
    equal(round.Paths.map(file => file.slice(file.lastIndexOf('/')+1)), layouts[round.Round]);
    equal(new Set(round.Paths.map(file => file.slice(0,file.lastIndexOf('/')))).size, 1);
    for (const mode of ['disabled','enabled']) for (const os of ['Linux','macOS','Windows']) {
      const context = {steps:{signpath:{outputs:{mode}}},runner:{os}};
      const active = expression(round.Condition, context);
      equal(active, mode === 'enabled' && (round.Round === 'runtime' || os === 'Windows'));
      // Model the runner's native success dependency, injecting only the
      // external action result. Return validation executes production code.
      for (const outcome of ['approved','rejected','action-error','timeout','missing','empty','extra','nested']) {
        const observed = [];
        let success = true;
        const directory = path.join(root, round.Round+'-'+mode+'-'+os+'-'+outcome);
        if (active) {
          observed.push(round.Upload,round.Action);
          success = ['approved','missing','empty','extra','nested'].includes(outcome);
          if (success) {
            observed.push(round.Verify);
            if (outcome !== 'missing') {
              fs.mkdirSync(directory);
              for (const name of layouts[round.Round]) fs.writeFileSync(path.join(directory,name),'signed fixture');
              const first = path.join(directory,layouts[round.Round][0]);
              if (outcome === 'empty') fs.writeFileSync(first,'');
              if (outcome === 'extra') fs.writeFileSync(path.join(directory,'pi.exe'),'third-party');
              if (outcome === 'nested') { fs.unlinkSync(first); fs.mkdirSync(first); }
            }
            try { checkReturned(round.Round,directory); } catch { success = false; }
          }
          if (success) observed.push(round.Consumer);
        }
        // Publishing depends on successful jobs; unsigned mode keeps its
        // original publication route, while enabled failures cannot reach it.
        if (success) observed.push('publish');
        const expected = !active ? ['publish'] : outcome === 'approved'
          ? [round.Upload,round.Action,round.Verify,round.Consumer,'publish']
          : ['rejected','action-error','timeout'].includes(outcome)
            ? [round.Upload,round.Action] : [round.Upload,round.Action,round.Verify];
        equal(observed,expected);
      }
    }
  }
} finally { fs.rmSync(root,{recursive:true,force:true}); }
console.log('PASS: '+checks+' action routing, outcome and production return-validator assertions');
`, map[string]any{"spine": spine, "rounds": rounds})
}

func TestSignPathWorkflowWiring(t *testing.T) {
	release := ciReadWorkflow(t, "ws-mcp-release.yml")
	reusable := ciReadWorkflow(t, "werkschaft-tauri-build.yml")
	jobs := ciWorkflowJobs(t, reusable)
	if len(jobs) != 4 {
		t.Fatalf("reusable topology=%v", jobs)
	}
	for job, needs := range map[string][]string{"package": {"retry-budget"}, "combine": {"package"}, "publish": {"combine"}} {
		if !reflect.DeepEqual(ciJobNeeds(t, jobs[job]), needs) {
			t.Fatalf("%s must propagate predecessor failures", job)
		}
	}
	for _, pair := range []struct{ job, minutes string }{{ciWorkflowJobs(t, release)["build"], "20"}, {jobs["package"], "50"}} {
		if signPathField(t, pair.job, 4, "timeout-minutes") != pair.minutes {
			t.Fatal("signing must preserve existing job timeouts")
		}
	}
	actions := 0
	for index, job := range []string{ciWorkflowJobs(t, release)["build"], jobs["package"]} {
		source, token := "vars.SIGNPATH_", "secrets.SIGNPATH_API_TOKEN"
		if index == 1 {
			source, token = "inputs.signpath_", "secrets.signpath_api_token"
		}
		for _, match := range regexp.MustCompile(`(?m)^      - name: (.+)$`).FindAllStringSubmatchIndex(job, -1) {
			name := job[match[2]:match[3]]
			block := ciStepBlock(t, job, name)
			if !strings.Contains(block, "uses: signpath/") {
				continue
			}
			actions++
			if signPathField(t, block, 8, "uses") != "signpath/github-action-submit-signing-request@v3" || signPathField(t, block, 8, "timeout-minutes") != "11" {
				t.Fatal("official bounded SignPath action required")
			}
			uploadStart := strings.LastIndex(job[:match[0]], "      - name:")
			upload := job[uploadStart:match[0]]
			id := signPathField(t, upload, 8, "id")
			for key, want := range map[string]string{"github-artifact-id": "${{ steps." + id + ".outputs.artifact-id }}", "wait-for-completion": "true", "wait-for-completion-timeout-in-seconds": "${{ steps.signpath.outputs.wait_seconds }}"} {
				if got := signPathField(t, block, 10, key); got != want {
					t.Fatalf("%s=%s, want %s", key, got, want)
				}
			}
			round := strings.TrimSuffix(strings.TrimPrefix(id, "signpath-"), "-upload")
			for key, suffix := range map[string]string{"organization-id": "ORGANIZATION_ID", "project-slug": "PROJECT_SLUG", "signing-policy-slug": "SIGNING_POLICY_SLUG", "artifact-configuration-slug": "ARTIFACT_CONFIGURATION_" + strings.ToUpper(round)} {
				if index == 1 {
					suffix = strings.ToLower(suffix)
				}
				if got := signPathField(t, block, 10, key); got != "${{ "+source+suffix+" }}" {
					t.Fatalf("%s must use explicit %s configuration: %s", key, round, got)
				}
			}
			if got := signPathField(t, block, 10, "api-token"); got != "${{ steps.signpath.outputs.mode == 'enabled' && "+token+" || '' }}" {
				t.Fatalf("raw token must be restricted to enabled official actions: %s", got)
			}
			if signPathField(t, block, 10, "output-artifact-directory") == "" {
				t.Fatal("action must return signed artifacts to an explicit directory")
			}
			if signPathField(t, upload, 8, "uses") != "actions/upload-artifact@v7" || signPathField(t, upload, 10, "if-no-files-found") != "error" {
				t.Fatal("SignPath requires native upload provenance and missing-file failure")
			}
			artifact := signPathField(t, upload, 10, "name")
			if !strings.Contains(artifact, "github.run_id") || !strings.Contains(artifact, "github.run_attempt") {
				t.Fatal("signing provenance must identify this run and attempt")
			}
		}
	}
	if actions != 3 {
		t.Fatalf("official signing actions=%d, want exactly three rounds", actions)
	}
	for _, pair := range []struct {
		text   string
		indent int
	}{{release, 0}, {jobs["package"], 4}} {
		permissions := ciMappingEntry(t, pair.text, pair.indent, "permissions")
		if signPathField(t, permissions, pair.indent+2, "actions") != "read" || strings.Count(permissions, ":") != 3 {
			t.Fatal("signing provenance needs actions:read and the existing contents permission only")
		}
	}
	if signPathField(t, ciWorkflowJobs(t, release)["build"], 4, "runs-on") != "ubuntu-latest" || strings.Contains(reusable, "self-hosted") {
		t.Fatal("SignPath predecessors must stay on GitHub-hosted runners")
	}
	for _, workflow := range []struct {
		text, secret string
		count        int
	}{{release, "secrets.SIGNPATH_API_TOKEN", 3}, {reusable, "secrets.signpath_api_token", 3}} {
		// One boolean presence check plus the action-only token(s), and the
		// stable caller's conditional reusable forward; no raw token in env.
		if strings.Count(workflow.text, workflow.secret) != workflow.count {
			t.Fatal("unexpected additional SignPath credential reader")
		}
	}
	call := ciMappingEntry(t, reusable, 2, "workflow_call")
	for _, name := range []string{"enabled", "organization_id", "project_slug", "signing_policy_slug", "artifact_configuration_runtime", "artifact_configuration_inner", "artifact_configuration_outer", "wait_seconds"} {
		entry := ciMappingEntry(t, call, 6, "signpath_"+name)
		typ, def := "string", `""`
		if name == "enabled" {
			typ, def = "boolean", "false"
		}
		if signPathField(t, entry, 8, "type") != typ || signPathField(t, entry, 8, "default") != def || signPathField(t, entry, 8, "required") != "false" {
			t.Fatalf("signpath_%s must be optional, typed, and disabled/empty by default", name)
		}
		forward := ciMappingEntry(t, ciWorkflowJobs(t, release)["tauri-desktop"], 6, "signpath_"+name)
		if !strings.Contains(forward, "needs.build.outputs.signpath_mode == 'enabled'") {
			t.Fatalf("%s must be forwarded only after explicit signing enablement", name)
		}
	}
	if strings.Contains(reusable, "vars.SIGNPATH_") {
		t.Fatal("reusable signing must not infer configuration from ambient repository vars")
	}
	secret := ciMappingEntry(t, ciMappingEntry(t, call, 4, "secrets"), 6, "signpath_api_token")
	if signPathField(t, secret, 8, "required") != "false" {
		t.Fatal("unsigned callers need no SignPath token")
	}
	forwardToken := signPathField(t, ciWorkflowJobs(t, release)["tauri-desktop"], 6, "signpath_api_token")
	if forwardToken != "${{ needs.build.outputs.signpath_mode == 'enabled' && secrets.SIGNPATH_API_TOKEN || '' }}" {
		t.Fatal("reusable credentials must only be forwarded after explicit enablement")
	}
	for _, job := range []string{jobs["combine"], jobs["publish"], ciWorkflowJobs(t, release)["tauri-desktop"]} {
		if strings.Contains(job, "always()") || strings.Contains(job, "continue-on-error:") {
			t.Fatal("publication must preserve predecessor success dependencies")
		}
	}
	deadline := ciStepBlock(t, jobs["retry-budget"], "Set retry deadline")
	if signPathEnv(t, deadline)["WS_RETRY_INPUT"] != "${{ inputs.retry_deadline }}" ||
		signPathField(t, ciWorkflowJobs(t, release)["tauri-desktop"], 6, "retry_deadline") != "${{ needs.build.outputs.retry_deadline }}" {
		t.Fatal("signing must carry the originating absolute retry deadline")
	}
	patterns := regexp.MustCompile(`(?m)^          pattern: (.+)$`).FindAllStringSubmatch(jobs["combine"], -1)
	var gotPatterns []string
	for _, pattern := range patterns {
		gotPatterns = append(gotPatterns, pattern[1])
	}
	if !reflect.DeepEqual(gotPatterns, []string{"tauri-*", "runtime-*"}) {
		t.Fatalf("publication must exclude unsigned SignPath provenance uploads: %v", gotPatterns)
	}
	canary := ciReadWorkflow(t, "ws-canary.yml")
	if strings.Contains(strings.ToLower(canary), "signpath") || !strings.Contains(canary, `if [ "${#files[@]}" -ne 35 ]; then`) {
		t.Fatal("canary must keep unsigned credentials and its exact 35-asset guard")
	}
	for _, pair := range []struct {
		job   string
		order []string
	}{
		{ciWorkflowJobs(t, release)["build"], []string{"Resolve the stable SignPath route", "Validate SignPath configuration", "Build release assets", "Upload unsigned Windows runtimes", "Sign Windows runtimes", "Finish signed runtime assets before hashing", "Verify release asset checksums", "Upload workflow artifact"}},
		{jobs["package"], []string{"Resolve the stable SignPath route", "Validate SignPath configuration", "Prepare Windows inner signing artifacts", "Upload unsigned Windows inner artifacts", "Sign Windows inner artifacts", "Verify returned Windows inner signatures", "Package the signed Windows inner artifacts", "Upload unsigned Windows outer artifacts", "Sign Windows outer artifacts", "Verify returned Windows outer signatures", "Finish Windows updater artifacts after Authenticode", "Upload verified platform assets"}},
	} {
		last := -1
		for _, name := range pair.order {
			index := strings.Index(pair.job, "      - name: "+name+"\n")
			if index <= last {
				t.Fatalf("%s must follow previous mutation/provenance boundary", name)
			}
			last = index
		}
	}
}
