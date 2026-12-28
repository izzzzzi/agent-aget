package cdp

import (
	"fmt"
	"strings"
)

func readableBodyExpr() string {
	return `(text => text && text.trim().length > 0)(document.body && document.body.innerText)`
}

func bodyTextExpr(lineLimit int) string {
	const body = `document.body ? document.body.innerText : ""`
	if lineLimit <= 0 {
		return body
	}
	// Match compactLines: split only on LF and use Unicode White_Space
	// (unlike JS trim). Keep one extra nonblank line for the truncated flag.
	return fmt.Sprintf(`(()=>{
		const text = %s;
		let count = 0;
		for (const line of text.matchAll(/\P{White_Space}[^\n]*/gu)) {
			if (++count > %d) return text.slice(0, line.index + line[0].length);
		}
		return text;
	})()`, body, lineLimit)
}

func readyStateExpr() string {
	return `document.readyState === 'complete' && !!document.body`
}

func visibleSelectorExpr(selector string) string {
	return fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(!e)return false;const r=e.getBoundingClientRect();const s=window.getComputedStyle(e);return r.width>0&&r.height>0&&s.visibility!=='hidden'&&s.display!=='none';})()`, selector)
}

func waitTextExpr(text string) string {
	return fmt.Sprintf(`document.body ? document.body.innerText.includes(%q) : false`, text)
}

func waitURLExpr(url string) string {
	return fmt.Sprintf(`location.href.includes(%q)`, strings.Trim(url, "*"))
}

func elementTextExpr(selector string) string {
	return fmt.Sprintf(`(()=>{const e=document.querySelector(%q);return e?(e.innerText||e.textContent||""):"";})()`, selector)
}

func elementInnerHTMLExpr(selector string) string {
	return fmt.Sprintf(`(()=>{const e=document.querySelector(%q);return e?e.innerHTML:"";})()`, selector)
}

func nodeExpr(selector string) string {
	return fmt.Sprintf(`document.querySelector(%q)`, selector)
}

func focusExpr(selector string) string {
	return fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(!e)throw new Error('element not found');e.focus({preventScroll:true});})()`, selector)
}

func clearValueExpr(selector string) string {
	return fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(!e)throw new Error('element not found');e.focus({preventScroll:true});e.value="";e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}));})()`, selector)
}

func clickPointExpr(selector string) string {
	return fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(!e)throw new Error('element not found');e.scrollIntoView({block:'center',inline:'center'});const r=e.getBoundingClientRect();return [r.left+r.width/2,r.top+r.height/2];})()`, selector)
}

func clickForcePointExpr(selector string) string {
	return fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(!e)throw new Error('element not found');e.scrollIntoView({block:'center',inline:'center'});const r=e.getBoundingClientRect();return [r.left+r.width/2,r.top+r.height/2,r.width,r.height];})()`, selector)
}

func clickDispatchFallbackExpr(selector string, x, y float64) string {
	return fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(e){const ev=new MouseEvent('click',{bubbles:true,cancelable:true,view:window,clientX:%f,clientY:%f});e.dispatchEvent(ev)}})()`, selector, x, y)
}

func occlusionScript(selector string) string {
	return fmt.Sprintf(`(() => {
	  const el = document.querySelector(%q);
	  if (!el) return "";
	  const r = el.getBoundingClientRect();
	  if (r.width === 0 || r.height === 0) return "";
	  const cx = r.left + r.width / 2, cy = r.top + r.height / 2;
	  if (cx < 0 || cy < 0 || cx > window.innerWidth || cy > window.innerHeight) return "";
	  const top = document.elementFromPoint(cx, cy);
	  if (!top || top === el || el.contains(top) || top.contains(el)) return "";
	  const id = top.id ? '#' + top.id : '';
	  const cls = (typeof top.className === 'string' && top.className) ? '.' + top.className.trim().split(/\s+/).join('.') : '';
	  const label = (top.getAttribute('aria-label') || (top.innerText || '').trim().slice(0, 40));
	  return (top.tagName.toLowerCase() + id + cls + (label ? ' [' + label + ']' : '')).slice(0, 120);
	})()`, selector)
}

func selectScript(selector, value string) string {
	return fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(!e||e.tagName!=='SELECT')throw new Error('not a select element');const wanted=%q;const options=Array.from(e.options);const option=options.find(o=>o.value===wanted)||options.find(o=>o.textContent.trim()===wanted);if(!option)throw new Error('select option not found: '+wanted);e.value=option.value;e.dispatchEvent(new Event('change',{bubbles:true}));e.dispatchEvent(new Event('input',{bubbles:true}));if(window.jQuery){try{window.jQuery(e).trigger('change');window.jQuery(e).trigger('change.select2')}catch(_){}}})()`, selector, value)
}

func checkScript(selector string, checked bool) string {
	if checked {
		return fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(e&&!e.checked){e.click()}})()`, selector)
	}
	return fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(e&&e.checked){e.click()}})()`, selector)
}

func isScript(selector, prop string) (string, bool) {
	checks := map[string]string{
		"visible":  fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(!e)return false;const r=e.getBoundingClientRect();const s=window.getComputedStyle(e);return r.width>0&&r.height>0&&s.visibility!=='hidden'&&s.display!=='none';})()`, selector),
		"hidden":   fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(!e)return true;const r=e.getBoundingClientRect();const s=window.getComputedStyle(e);return r.width===0||r.height===0||s.visibility==='hidden'||s.display==='none';})()`, selector),
		"enabled":  fmt.Sprintf(`(()=>{const e=document.querySelector(%q);return e!==null&&!e.disabled&&e.getAttribute('aria-disabled')!=='true';})()`, selector),
		"disabled": fmt.Sprintf(`(()=>{const e=document.querySelector(%q);return e===null||e.disabled||e.getAttribute('aria-disabled')==='true';})()`, selector),
		"checked":  fmt.Sprintf(`(()=>{const e=document.querySelector(%q);return e!==null&&(e.checked===true||e.getAttribute('aria-checked')==='true');})()`, selector),
		"editable": fmt.Sprintf(`(()=>{const e=document.querySelector(%q);if(!e)return false;if(e.readOnly||e.disabled)return false;const t=e.tagName;return t==='INPUT'||t==='TEXTAREA'||t==='SELECT'||e.getAttribute('contenteditable')==='true';})()`, selector),
		"focused":  fmt.Sprintf(`document.querySelector(%q)===document.activeElement`, selector),
	}
	script, ok := checks[prop]
	return script, ok
}
