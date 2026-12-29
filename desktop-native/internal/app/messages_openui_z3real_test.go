//go:build z3real

package app

import (
	"testing"
	"time"
)

func TestZ3RealOpenUI(t *testing.T) {
	p := z3RealView.Page()
	run := func(js string) any {
		t.Helper()
		v, err := p.Eval(js)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	wait := func(js string) {
		t.Helper()
		for i := 0; i < 120; i++ {
			if ok, _ := p.Eval(js); ok == true {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("failed %s. Text %v", js, run("document.body.innerText.slice(0,320)"))
	}
	p.LoadHTML(bpgFullDoc(openUIPage, bpgThemeSnap{}), "")
	wait("document.readyState==='complete' && !!document.getElementById('openui')")
	run(openUIBoot())
	run(openUIUpdate(`root = Card([CardHeader("Preview"), x])`, true))
	wait("document.body.innerText.includes('Preview') && document.getElementById('openui').inert")
	run(openUIUpdate(openUIExample, false))
	wait("document.body.innerText.includes('Count 2') && !document.getElementById('openui').inert")
	run("document.querySelector('button').click()")
	wait("document.body.innerText.includes('Count 3')")
	run("window.sendPrompt=t=>window.reply=t; document.querySelectorAll('button')[1].click();return true")
	wait("window.reply === 'Continue'")
	run(bpgThemeJS(bpgThemeSnap{dark: true}))
	wait("document.documentElement.dataset.openuiTheme==='dark' && document.body.innerText.includes('Count 3')")
	run(openUIUpdate(`root = Card([BarChart(["甲","乙"],[Series("实验",[12,18])]),Tabs([TabItem("a","首项",[TextContent("甲方")]),TabItem("b","次项",[TextContent("乙方")])])])`, false))
	wait("document.querySelector('#openui svg')!==null && document.body.innerText.includes('甲方')")
	run(openUIUpdate("root = MissingComponent(\"</script><script>window.bad=1</script>\")", false))
	wait("!window.bad && document.body.innerText.includes('MissingComponent')")
	run(openUIUpdate(openUIExample, false))
	wait("document.body.innerText.includes('Count') && !document.body.innerText.includes('MissingComponent')")
}
