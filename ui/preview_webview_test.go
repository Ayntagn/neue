// spec: FEAT-001 / EV-UI-009, EV-UI-021, EV-UI-031
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestPreviewRendersVaultContentWithoutLoadingResources(t *testing.T) {
	src := `# Fixture

A <b>literal</b> tag, a [reference](https://example.invalid/reference), and
an [unsafe destination](javascript:void%280%29).

![alt text](https://example.invalid/image.png)

<iframe src="local-preview.html"></iframe>
`
	body, title := renderPreview(parser.New(parser.GFM), src, "fixture.md")
	if title != "Fixture" {
		t.Errorf("preview title = %q, want the document heading", title)
	}
	for _, want := range []string{
		`<h1 id="fixture">Fixture</h1>`,
		`<b>literal</b>`,
		`<a href="https://example.invalid/reference">reference</a>`,
		`an unsafe destination.`,
		`alt text</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview did not render %q in %s", want, body)
		}
	}
	for _, unwanted := range []string{`<iframe`, `<img`, `href="javascript:`, `image.png`} {
		if strings.Contains(body, unwanted) {
			t.Errorf("preview emitted %q as active markup in %s", unwanted, body)
		}
	}
}

// spec: FEAT-001 / EV-UI-046
func TestPreviewPreservesFormulaBoundaries(t *testing.T) {
	source := "Price $5 and $12.00. Escaped \\$x^2$. Code `$x^2$`.\n\n" +
		"Inline $a < b$.\n\n$$\ny = x^2 + 1\n$$\n\n" +
		"```text\n$$ x^2 $$\n```\n\n$$\nunfinished"
	body, _ := renderPreview(parser.New(webPreviewExtensions), source, "Formula boundaries")
	for _, want := range []string{
		`Price $5 and $12.00. Escaped $x^2$. Code <code>$x^2$</code>.`,
		`<span class="math-inline">a &lt; b</span>`,
		`<div class="math-display">y = x^2 + 1</div>`,
		"<pre><code>$$ x^2 $$\n</code></pre>",
		"<div class=\"raw-markup\">$$\nunfinished</div>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview omitted %q in %s", want, body)
		}
	}
	if strings.Count(body, `class="math-inline"`)+strings.Count(body, `class="math-display"`) != 2 {
		t.Errorf("preview applied math outside the two closed formulas in %s", body)
	}
}

// spec: FEAT-001 / EV-MYGO-411
func TestPreviewPreservesCodeAfterStrayDollarInInlineBlocks(t *testing.T) {
	const source = "Plain $x^2+1$.\n\n" +
		"# $GOPATH/src `PATH=$GOPATH/bin`\n\n" +
		"> $GOPATH/src\n> `PATH=$GOPATH/bin` and $x^2+1$.\n\n" +
		"| Setting |\n| --- |\n| $GOPATH/src `PATH=$GOPATH/bin` and $x^2+1$ |\n"
	body, _ := renderPreview(parser.New(webPreviewExtensions), source, "Code and math")
	for _, want := range []string{
		`<p>Plain <span class="math-inline">x^2+1</span>.</p>`,
		`$GOPATH/src <code>PATH=$GOPATH/bin</code></h1>`,
		`$GOPATH/src<br><code>PATH=$GOPATH/bin</code> and <span class="math-inline">x^2+1</span>.`,
		`<td>$GOPATH/src <code>PATH=$GOPATH/bin</code> and <span class="math-inline">x^2+1</span></td>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview omitted %q in %s", want, body)
		}
	}
}

// spec: FEAT-001 / EV-MYGO-287
func TestPreviewRendersDigitLeadingInlineMath(t *testing.T) {
	source := `余额 $5 和 $12.00， $ 有正零和负零之分。错误仅发生在和的绝对值大于 $2^{n-1}$ 时。负数 $-N$ 的反码为 $\bar{N}=(2^{n}-1)-N$。系数 $2$，小数 $123.45$。`
	body, _ := renderPreview(parser.New(webPreviewExtensions), source, "Formula boundaries")
	want := `余额 $5 和 $12.00， $ 有正零和负零之分。错误仅发生在和的绝对值大于 <span class="math-inline">2^{n-1}</span> 时。负数 <span class="math-inline">-N</span> 的反码为 <span class="math-inline">\bar{N}=(2^{n}-1)-N</span>。系数 <span class="math-inline">2</span>，小数 <span class="math-inline">123.45</span>。`
	if !strings.Contains(body, want) {
		t.Fatalf("preview = %s, want %s", body, want)
	}
}

// spec: FEAT-001 / EV-MYGO-330, EV-MYGO-332
func TestPreviewKeepsSlashFormulasSeparateFromProse(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{
			"ratio test",
			`也可用 $1/R=\lim_{n\to\infty}|a_{n+1}/a_n|$。倒数按 $1/0=\infty$、$1/\infty=0$ 理解。幂级数在 $|w|<R$ 内绝对收敛，在 $|w|>R$ 处发散。`,
			`也可用 <span class="math-inline">1/R=\lim_{n\to\infty}|a_{n+1}/a_n|</span>。倒数按 <span class="math-inline">1/0=\infty</span>、<span class="math-inline">1/\infty=0</span> 理解。幂级数在 <span class="math-inline">|w|&lt;R</span> 内绝对收敛，在 <span class="math-inline">|w|&gt;R</span> 处发散。`,
		},
		{
			"residue",
			`令 $w=z-2$，则 $1/[(z-1)(z-2)^3]=1/[w^3(1+w)]$。在 $0<|w|<1$，前三项为 $w^{-3}-w^{-2}+w^{-1}$。`,
			`令 <span class="math-inline">w=z-2</span>，则 <span class="math-inline">1/[(z-1)(z-2)^3]=1/[w^3(1+w)]</span>。在 <span class="math-inline">0&lt;|w|&lt;1</span>，前三项为 <span class="math-inline">w^{-3}-w^{-2}+w^{-1}</span>。`,
		},
		{
			"impulse train",
			`周期脉冲列 $\sum_{k\in\mathbb Z}\delta(t-kT)$ 的每个傅里叶级数系数都是 $1/T$，故其变换为 $\frac{2\pi}{T}\sum_{n\in\mathbb Z}\delta(\omega-2\pi n/T)$。`,
			`周期脉冲列 <span class="math-inline">\sum_{k\in\mathbb Z}\delta(t-kT)</span> 的每个傅里叶级数系数都是 <span class="math-inline">1/T</span>，故其变换为 <span class="math-inline">\frac{2\pi}{T}\sum_{n\in\mathbb Z}\delta(\omega-2\pi n/T)</span>。`,
		},
		{
			"derivative denominator",
			`两处的留数分别为 $1/g(0)$ 和 $1/g'(1)$。再令 $r\uparrow2$，复核 $1/g''$。`,
			`两处的留数分别为 <span class="math-inline">1/g(0)</span> 和 <span class="math-inline">1/g&#39;(1)</span>。再令 <span class="math-inline">r\uparrow2</span>，复核 <span class="math-inline">1/g&#39;&#39;</span>。`,
		},
		{
			"subscription price",
			`订阅 $12/month，令$x$。费用 $10/月，令$y$。选 $12/month's plan，令$z$。系数为 $1/T$。`,
			`订阅 $12/month，令<span class="math-inline">x</span>。费用 $10/月，令<span class="math-inline">y</span>。选 $12/month&#39;s plan，令<span class="math-inline">z</span>。系数为 <span class="math-inline">1/T</span>。`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, _ := renderPreview(parser.New(webPreviewExtensions), tc.source, tc.name)
			if !strings.Contains(body, tc.want) {
				t.Fatalf("preview = %s, want %s", body, tc.want)
			}
		})
	}
}

// spec: FEAT-001 / EV-MYGO-331
func TestPreviewDisplayMathCanBeginAfterProse(t *testing.T) {
	const source = `上一行说明一致收敛。
当 $n>N$ 时，有 $$
\lvert s(z)-s_{n}(z) \rvert <\varepsilon
$$
在定义域上恒成立。

取 $0<|z|<1$，再展开。
$$
g(z)=\sum_{n=0}^{\infty}z^n
$$

![[figure.png]]

# 五、留数
孤立奇点 $z_0$。

$$
h(z)=1/z
$$
`
	parsed := parser.New(webPreviewExtensions)
	body, _ := renderPreview(parsed, source, "Display math")
	for _, want := range []string{
		`当 <span class="math-inline">n&gt;N</span> 时，有</p>`,
		`<div class="math-display">\lvert s(z)-s_{n}(z) \rvert &lt;\varepsilon</div>`,
		`<p>在定义域上恒成立。</p>`,
		`<div class="math-display">g(z)=\sum_{n=0}^{\infty}z^n</div>`,
		`<p>![[figure.png]]</p>`,
		`>五、留数</h1>`,
		`<p>孤立奇点 <span class="math-inline">z_0</span>。</p>`,
		`<div class="math-display">h(z)=1/z</div>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("preview did not render %q separately in %s", want, body)
		}
	}
	// A change on the same source line as the opener must reparse both blocks.
	for _, text := range []string{
		strings.Replace(source, "时，有", "时，以下式成立", 1),
		strings.Replace(source, "s_{n}(z)", "s_{n+1}(z)", 1),
		source,
	} {
		got, _ := renderPreview(parsed, text, "Display math")
		want, _ := renderPreview(parser.New(webPreviewExtensions), text, "Display math")
		if got != want {
			t.Fatalf("incremental preview = %s, fresh preview = %s", got, want)
		}
	}
}

// spec: FEAT-001 / EV-MYGO-331
func TestPreviewPreservesInlineDollarMarkup(t *testing.T) {
	source := "单行 $$x^2$$\n\n转义的美元符号 \\$$\n仍是段落。\n\n" +
		"跨行代码 `code $$\nsecond line` 保留原样。"
	body, _ := renderPreview(parser.New(webPreviewExtensions), source, "Inline dollar markup")
	for _, want := range []string{
		`<p>单行 <span class="math-display">x^2</span></p>`,
		"转义的美元符号 $$\n仍是段落。",
		"<code>code $$ second line</code>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("preview did not preserve %q in %s", want, body)
		}
	}
}

// spec: FEAT-001 / EV-UI-047
func TestPreviewRecognizesMermaidFences(t *testing.T) {
	source := "```MERMAID\nflowchart LR\n  A[开始] --> B[结束]\n```\n\n" +
		"```mermaid[bg:teal,background:none]\nflowchart LR\n  A[<br>] --> B\n```\n\n" +
		"```mermaid-example\nflowchart LR\n  A --> B\n```\n\n" +
		"```mermaid\nunfinished"
	preview, _ := renderPreviewResources(parser.New(webPreviewExtensions), source, "Mermaid", nil, "", true)
	for _, want := range []string{
		"<pre class=\"mermaid\" data-mermaid-background=\"\"><code>flowchart LR\n  A[开始] --&gt; B[结束]\n",
		"<pre class=\"mermaid\" data-mermaid-background=\"none\"><code>flowchart LR\n  A[&lt;br&gt;] --&gt; B\n",
		"<pre><code>flowchart LR\n  A --&gt; B\n",
		"<pre><code>unfinished\n</code></pre>",
	} {
		if !strings.Contains(preview, want) {
			t.Errorf("preview omitted %q in %s", want, preview)
		}
	}
	if strings.Count(preview, mermaidBlockStart) != 2 {
		t.Errorf("preview recognized the wrong Mermaid fences in %s", preview)
	}
	static, _ := renderPreview(parser.New(webPreviewExtensions), source, "Mermaid")
	if strings.Contains(static, mermaidBlockStart) || strings.Count(static, "<pre><code>") != 4 {
		t.Errorf("static export changed the fenced source in %s", static)
	}
}

// spec: FEAT-001 / EV-UI-048
func TestPreviewVegaInlinesVaultData(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Vault")
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"data/quarterly.json": `{"rows":[{"name":"甲","value":2}]}`,
		"data/daily.csv":      "name,value\n乙,3\n",
		"data/lookup.tsv":     "name\tlabel\n甲\tQ1\n",
		"../outside.json":     `[{"name":"outside"}]`,
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	res := &previewResources{vault: vault, chartBytesRemaining: 12 << 20}
	src := `{"data":{"url":"data/quarterly.json","format":{"property":"rows"}},` +
		`"layer":[{"data":{"url":"daily.csv"}},{"data":{"url":"../../outside.json"}}],` +
		`"transform":[{"lookup":"name","from":{"data":{"url":"../data/lookup.tsv"},"key":"name"}}]}`
	preview, _ := renderPreviewResources(parser.New(webPreviewExtensions), "```VEGA-LITE\n"+src+"\n```\n", "Chart", res, "Notes/Chart.md", true)
	for _, want := range []string{
		`class="vega-lite" data-vega-preview`,
		`&#34;values&#34;:[{&#34;name&#34;:&#34;甲&#34;,&#34;value&#34;:2}]`,
		`&#34;parse&#34;:&#34;auto&#34;,&#34;type&#34;:&#34;csv&#34;`,
		`&#34;type&#34;:&#34;tsv&#34;`,
		`&#34;url&#34;:&#34;../../outside.json&#34;`,
	} {
		if !strings.Contains(preview, want) {
			t.Errorf("chart preview omitted %q in %s", want, preview)
		}
	}
	if strings.Contains(preview, `&#34;name&#34;:&#34;outside&#34;`) {
		t.Fatal("chart preview loaded data outside the Vault")
	}
}
