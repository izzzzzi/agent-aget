package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	cdprotocol "github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/izzzzzi/agent-aget/internal/cdp"
	profilestore "github.com/izzzzzi/agent-aget/internal/profile"
	"github.com/izzzzzi/agent-aget/internal/state"
)

// injectCookiesAndReload connects to the browser via CDP, injects cookies into
// the existing page, and reloads so the page picks up the cookies. The CDP
// connection is temporary — it's dropped after reload, but the tab stays open.
func injectCookiesAndReload(debugURL, targetURL string, cookieParams []*network.CookieParam, targetIDs ...string) error {
	// Wait for CDP debug port to be ready
	ctx, cancel := context.WithTimeout(context.Background(), cdpReadyTimeout)
	defer cancel()
	if err := waitForCDPPort(ctx, debugURL); err != nil {
		return fmt.Errorf("browser CDP port not ready: %w", err)
	}

	// Connect directly to the existing page target over its own websocket,
	// without enabling Runtime/Page/DOM (stealth-safe).
	targetID := ""
	if len(targetIDs) > 0 {
		targetID = targetIDs[0]
	}
	driver, err := cdp.NewSessionDriverForTarget(ctx, debugURL, targetID)
	if err != nil {
		return fmt.Errorf("cdp connect: %w", err)
	}
	defer driver.Close(context.Background())

	if err := driver.SetCookies(ctx, cookieParams); err != nil {
		return fmt.Errorf("cdp inject cookies: %w", err)
	}
	if err := driver.Navigate(ctx, targetURL, false); err != nil {
		return fmt.Errorf("cdp reload: %w", err)
	}

	return nil
}

func profileStorageExpression(saved *profilestore.Storage) (string, error) {
	data, err := json.Marshal(saved)
	if err != nil {
		return "", err
	}
	// The origin check and writes happen in one evaluation, so navigation cannot
	// occur between checking the origin and writing the authentication data.
	return fmt.Sprintf(`(function(){
 const saved = %s;
 if (location.origin !== saved.origin) return "origin_mismatch";
 for (const [key, value] of Object.entries(saved.data)) localStorage.setItem(key, value);
 return "restored";
})()`, data), nil
}

func injectProfileStorage(debugURL string, saved *profilestore.Storage, targetIDs ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cdpReadyTimeout)
	defer cancel()
	if err := waitForCDPPort(ctx, debugURL); err != nil {
		return fmt.Errorf("restore profile storage: %w", err)
	}
	targetID := ""
	if len(targetIDs) > 0 {
		targetID = targetIDs[0]
	}
	driver, err := cdp.NewSessionDriverForTarget(ctx, debugURL, targetID)
	if err != nil {
		return fmt.Errorf("restore profile storage: %w", err)
	}
	defer driver.Close(context.Background())
	expr, err := profileStorageExpression(saved)
	if err != nil {
		return err
	}
	result, err := driver.EvalString(ctx, expr)
	if err != nil {
		return fmt.Errorf("restore profile storage: %w", err)
	}
	if result != "restored" {
		return fmt.Errorf("profile storage origin mismatch: saved for %s; open that origin or run `aget profile save NAME -s SID` for the intended site", saved.Origin)
	}
	// SPA applications read localStorage during boot. Reload only after the
	// origin-checked restoration has completed successfully.
	if err := driver.Reload(ctx, false); err != nil {
		return fmt.Errorf("reload after profile storage restore: %w", err)
	}
	return nil
}

// saveBrowserState connects to a CDP browser and saves cookies + localStorage.
func saveBrowserState(debugURL, name string, contextIDs ...string) (int, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := waitForCDPPort(ctx, debugURL); err != nil {
		return 0, 0, fmt.Errorf("browser not ready: %w", err)
	}

	targetID, frameID := "", ""
	if len(contextIDs) > 0 {
		targetID = contextIDs[0]
	}
	if len(contextIDs) > 1 {
		frameID = contextIDs[1]
	}
	driver, err := cdp.NewSessionDriverForContext(ctx, debugURL, targetID, frameID)
	if err != nil {
		return 0, 0, fmt.Errorf("cdp connect: %w", err)
	}
	defer driver.Close(context.Background())

	// 1. Get all cookies via CDP
	cookies, err := driver.GetCookies(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("get cookies: %w", err)
	}

	// Capture origin and storage together before replacing saved auth state.
	storageJSON, err := driver.EvalString(ctx, `JSON.stringify({origin: location.origin, data: Object.fromEntries(Object.entries(window.localStorage))})`)
	if err != nil {
		return 0, 0, fmt.Errorf("get localStorage: %w", err)
	}
	savedStorage, err := profilestore.DecodeStorage([]byte(storageJSON))
	if err != nil {
		return 0, 0, err
	}

	params := make([]*network.CookieParam, 0, len(cookies))
	for _, c := range cookies {
		p := &network.CookieParam{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path, Secure: c.Secure, HTTPOnly: c.HTTPOnly, SameSite: c.SameSite}
		if c.Expires > 0 {
			expires := cdprotocol.TimeSinceEpoch(time.Unix(int64(c.Expires), 0))
			p.Expires = &expires
		}
		params = append(params, p)
	}
	cookieData, err := json.Marshal(params)
	if err != nil {
		return 0, 0, err
	}
	cookiesSaved := len(params)
	var storage []byte
	storageSaved := 0
	if len(savedStorage.Data) > 0 {
		storage = []byte(storageJSON)
		storageSaved = len(storage)
	}
	if err := profilestore.NewStore(state.ProfileMetaPath()).SaveExport(name, cookieData, storage, false); err != nil {
		return 0, 0, fmt.Errorf("write exported state: %w", err)
	}
	return cookiesSaved, storageSaved, nil
}
