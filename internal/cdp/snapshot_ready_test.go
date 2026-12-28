package cdp

import (
	"os/exec"
	"testing"
)

func TestSnapshotReadinessWithoutText(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node required for snapshot expression test")
	}
	script := `
const assert = require('node:assert/strict');
const controls = [];
const document = {body:{innerText:''}, readyState:'complete', querySelectorAll:() => controls};
const ready = () => ` + snapshotReadyExpr() + `;
assert.equal(ready(), false);
const control = {
  checkVisibility: opts => opts.opacityProperty && opts.visibilityProperty,
  closest: () => null,
  getBoundingClientRect: () => ({width:20, height:10})
};
controls.push({}, {...control, checkVisibility:() => false}, {...control, closest:() => control},
  {...control, getBoundingClientRect:() => ({width:0, height:10})});
assert.equal(ready(), false);
controls.push(control);
document.readyState = 'loading';
assert.equal(ready(), false);
document.readyState = 'complete';
assert.equal(ready(), true);
controls.length = 0;
document.body.innerText = 'Loaded';
assert.equal(ready(), true);
`
	if out, err := exec.Command(node, "-e", script).CombinedOutput(); err != nil {
		t.Fatalf("snapshot readiness: %v\n%s", err, out)
	}
}
