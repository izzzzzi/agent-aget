'use strict';

const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawnSync } = require('node:child_process');

// Each replacement must be unique. Only the named assertion counts as evidence.
const cases = [
  ["deny","page/service","case policy.Deny:\n\t\treturn ErrActionDenied","case policy.Deny:\n\t\treturn nil","TestClickTargetsEnforcePolicy/force=false/deny","want action denied by policy"],
  ["frame","page/service","record.TargetID != s.targetID || record.FrameID != s.frameID","record.TargetID != s.targetID","TestRefsCannotCrossTargetOrFrame","stale context accepted"],
  ["confirm","cli/batch","stepSvc = svc.WithConfirmedCopy(true)","stepSvc = svc.WithConfirmed(true)","TestBatchPerStepConfirmDoesNotLeakToNextStep","second click must still require confirmation"],
  ["double-click","cli/batch","result := batchTargetResult(\"click\", step)","_ = stepSvc.ClickTarget(ctx, batchTarget(sid, step))\n\t\tresult := batchTargetResult(\"click\", step)","TestBatchPerStepConfirmDoesNotLeakToNextStep","click count = 2, want 1"],
  ["count","cli/network","\"total\":    len(entries)","\"total\":    store.Len()","TestNetworkReplayCLI","filtered counts or IDs"],
  ["request","cli/network","\"method\":             req.Method","\"method\":             \"GET\"","TestNetworkReplayCLI","method=GET"],
  ["response","cli/network","bodyPreview := req.ResponseBody","bodyPreview := req.RequestBody","TestNetworkReplayCLI","response=\"quantity=2\""],
  ["preview","cli/network","len(bodyPreview) > 1000","len(bodyPreview) >= 1000","TestNetworkPreviewCLI/exact","preview mismatch"],
  ["sensitive","cli/network","if !includeSensitive {\n\t\t\t\treq = network.Redacted(req)\n\t\t\t}\n\t\t\t// Truncate","if false {\n\t\t\t\treq = network.Redacted(req)\n\t\t\t}\n\t\t\t// Truncate","TestNetworkReplayCLI","get redaction changed safe data or leaked credentials"],
  ["har","cli/network","network.HAR(store.List(), include)","network.HAR(store.List(), !include)","TestNetworkReplayCLI","HAR leaked credentials"],
  ["restart","network/store","s.nextID = header.ID + 1","s.nextID = header.ID","TestStoreReloadsLargeRecordsAndContinuesIDs","restart appended ID 3"],
  ["recovery","profile/store","if filepath.Base(s.path) == \"profiles.json\" {","if filepath.Base(s.path) == \"disabled\" {","TestExportRecoveryAfterPartialWrite",".storage <nil>"],
  ["journal","profile/export","return os.Remove(path)","return nil","TestExportRecoveryAfterPartialWrite","pending journal not cleared"],
  ["capture-error","network/capture","delete(c.pending, string(e.RequestID))\n\t\t\tc.report(err)","delete(c.pending, string(e.RequestID))","TestCaptureDrainsAndPropagatesWriteFailure","missing listener error"],
  ["budget","response/response","maxBytes < 256","maxBytes < 255","TestMarshalLimitedValidationAndUnlimited","accepted budget 255"],
  ["binding","network/store","s := load(path, id, false)\n\treturn s.Get(id), s.err","s := load(path, 1, false)\n\treturn s.Get(1), s.err","TestWriterReplayAndRecovery","replay:"],
  ["duplicate-export","profile/export","(createOnly || name != r.Name)","name != r.Name","TestConcurrentCreateOnlyExport","create-only outcomes"],
  ["post-method","network/capture","Method:          p.Method,","Method:          \"GET\",","TestEncodedPostDataEntriesProduceRawBodyAndRedactedPresentation","capture mismatch"],
  ["read","cli/page","result.OK = true\n\t\t\treturn writeJSON(cmd, result)","result.OK = true\n\t\t\tresult.Text = nil\n\t\t\treturn writeJSON(cmd, result)","TestPageReadReturnsSelectedLines","limited read mismatch"],
  ["list-method","cli/network","\"method\":       r.Method,","\"method\":       \"GET\",","TestNetworkReplayCLI","filtered method = \"GET\", want POST"],
  ["har-opt-in","cli/network","network.HAR(store.List(), include)","network.HAR(store.List(), false)","TestNetworkReplayCLI","HAR opt-in lost original request URL"],
  ["curl-private","cli/network","if !includeSensitive {\n\t\t\t\t// curl only emits the request. Drop the unused response before redaction.\n\t\t\t\treq.ResponseHeaders = nil\n\t\t\t\treq.ResponseBody = \"\"\n\t\t\t\treq = network.Redacted(req)\n\t\t\t}\n\t\t\tcurl := network.Curl(req)","curl := network.Curl(req)","TestNetworkCurlPrivacyCLI","curl leaked credentials by default"],
  ["profile-update","profile/export"," && (createOnly || name != r.Name)","","TestExportUpdatesExistingProfile","update rejected: profile already exists"],
  ["precision","network/export","decoder.UseNumber()","","TestRedactionPreservesNumericValues","9007199254740992"],
  ["stop-diagnostics","cli/network","if data, _ := os.ReadFile(state.NetworkErrPath(sid)); len(data) > 0 {","if data, _ := os.ReadFile(state.NetworkErrPath(sid)); len(data) < 0 {","TestNetworkStopAfterListenerFailure","lost listener diagnostics: code=\"capture_not_active\""],
];

const root = path.resolve(__dirname, '..');
const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'aget-mut-'));
const env = { ...process.env, AGET_STATE_DIR: path.join(dir, 'state'), GOWORK: 'off' };
for (const key of ['AGET_BROWSER_PATH', 'AGET_RUN_CHROME_TESTS', 'AGET_POLICY', 'AGET_ENCRYPTION_KEY']) delete env[key];

function test(pkg, name) {
  const pattern = name.split('/').map(part => '^' + part + '$').join('/');
  const run = spawnSync('go', ['test', '-json', '-count=1', '-run', pattern, './internal/' + pkg], {
    cwd: dir, env, encoding: 'utf8', maxBuffer: 8 << 20,
  });
  if (run.error) throw run.error;
  const events = run.stdout.trim().split('\n').map(JSON.parse);
  const output = events.map(e => e.Output || '').join('');
  if (run.signal || /panic:|fatal error:|timed out|\[build failed\]/i.test(output)) {
    throw Error(name + ' invalid run\n' + run.stderr + output.slice(-1500));
  }
  const lines = events.filter(e => e.Test === name);
  if (run.status === 0 && lines.some(e => e.Action === 'pass')) return '';
  if (run.status === 1 && lines.some(e => e.Action === 'fail')) {
    const assertion = lines.find(e => /_test\.go:\d+:/.test(e.Output));
    if (assertion) return assertion.Output.trim();
  }
  throw Error(name + ' missing result or invalid run\n' + run.stderr + output.slice(-1500));
}

try {
  for (const entry of ['go.mod', 'go.sum', 'internal', 'cmd/aget']) {
    fs.cpSync(path.join(root, entry), path.join(dir, entry), { recursive: true });
  }
  const passed = new Set();
  let detected = 0;
  for (const [id, file, before, after, name, reason] of cases) {
    const src = path.join(dir, 'internal', file + '.go');
    const original = fs.readFileSync(src, 'utf8');
    if (original.split(before).length !== 2 || before === after) throw Error(id + ' stale mutation');
    const pkg = file.split('/')[0];
    const key = pkg + '/' + name;
    if (!passed.has(key)) {
      const failure = test(pkg, name);
      if (failure) throw Error('Baseline failed ' + key + ' ' + failure);
      passed.add(key);
    }
    try {
      fs.writeFileSync(src, original.replace(before, () => after));
      const failure = test(pkg, name);
      if (failure.includes(reason)) {
        detected++;
        console.log('DETECTED', id, key, failure);
      } else {
        console.error(failure ? 'UNEXPECTED' : 'SURVIVED', id, key, failure);
        process.exitCode = 1;
      }
    } finally {
      fs.writeFileSync(src, original);
    }
  }
  console.log('Detected', detected, 'of', cases.length);
} finally {
  fs.rmSync(dir, { recursive: true, force: true });
}
