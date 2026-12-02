package ui

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// The hashed classic scripts retain the upstream bundles' global declarations.
// The API check also handles headings that become named window properties.
func previewAssetLoader(present, readyEvent string, bundles ...[]byte) func() (string, error) {
	return func() (string, error) {
		var script strings.Builder
		fmt.Fprintf(&script, "(function(){\nif (!(%s)) { for (const source of [", present)
		for _, bundle := range bundles {
			literal, err := previewAssetLiteral(bundle)
			if err != nil {
				return "", err
			}
			script.Write(literal)
			script.WriteByte(',')
		}
		script.WriteString(`]) {
  const script = document.createElement("script");
  script.textContent = source;
  document.head.append(script);
  script.remove();
}}`)
		fmt.Fprintf(&script, `
if (!(%s)) throw new Error("Preview renderer did not load");
window.dispatchEvent(new Event(%q));
return true;
})()`, present, readyEvent)
		return script.String(), nil
	}
}

func previewAssetLiteral(bundle []byte) ([]byte, error) {
	reader, err := gzip.NewReader(bytes.NewReader(bundle))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	source, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	return json.Marshal(string(source))
}

func previewProtocolLoader(present, readyEvent, install string, names ...string) (string, error) {
	sources := make([]string, 0, len(names))
	for _, name := range names {
		src, err := previewStaticURL(name)
		if err != nil {
			return "", err
		}
		sources = append(sources, src)
	}
	urls, _ := json.Marshal(sources)
	return fmt.Sprintf(`(async function(){
const loads = window[Symbol.for("cyberwriter:preview-asset-loads")] ??= new Map();
const event = %[4]q;
let pending = loads.get(event);
if (!pending) {
  pending = (async () => {
    const deadline = Date.now() + 4000;
    for (const source of %[2]s) {
      if (%[1]s) break;
      await new Promise((resolve, reject) => {
        const script = document.createElement("script");
        const finish = error => {
          clearTimeout(timeout);
          script.remove();
          if (error) reject(error);
          else resolve();
        };
        const timeout = setTimeout(() => finish(new Error("Preview script load timed out")), Math.max(0, deadline - Date.now()));
        script.src = source;
        script.onload = () => finish();
        script.onerror = () => finish(new Error("Preview script could not load"));
        document.head.append(script);
      });
    }
    if (!(%[1]s)) throw new Error("Preview renderer did not load");
    %[3]s
  })().finally(() => loads.delete(event));
  loads.set(event, pending);
}
await pending;
window.dispatchEvent(new Event(event));
return true;
})()`, present, urls, install, readyEvent), nil
}

func evalLivePreviewAsset(ctx context.Context, page *mygo.Page, preferred, fallback func() (string, error)) error {
	eval := func(ctx context.Context, loader func() (string, error)) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		script, err := loader()
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err = page.EvalContext(ctx, script)
		return err
	}
	if preferred != nil && mygo.Protocol.IsHandled(previewStaticScheme) {
		protocolCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		err := eval(protocolCtx, preferred)
		cancel()
		if err == nil {
			return nil
		}
	}
	return eval(ctx, fallback)
}

func loadPreviewAsset(page *mygo.Page, name string, preferred, fallback func() (string, error)) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := evalLivePreviewAsset(ctx, page, preferred, fallback); err != nil {
		log.Printf("Load Markdown Preview %s: %v", name, err)
	}
}
