package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId   = user32.NewProc("GetWindowThreadProcessId")
	procOpenProcess                = kernel32.NewProc("OpenProcess")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle                = kernel32.NewProc("CloseHandle")
)

const processQueryLimitedInformation = 0x1000
const dataFile = "cadence.json"
const styleCSS = `
:root{
	--bg:#1b1526;	--surface:#2a2038;	--text:#ece3da; --muted:#ab9bbd;	--accent:#e0a079;	--radius:10px;	--gap:14px; --line:#433353; --terra:#bf7a53;
	}
	*{box-sizing:border-box;}
	body{margin:0;background:var(--bg);color:var(--text);font:400 21px/1.4 "VT323",monospace;}
	main{width:min(720px,100% - 2rem);margin:3rem auto;position:relative;z-index:1;}
	h1{font-family:"Press Start 2P",monospace;font-size:1.1rem;font-weight:400;margin:0;}
	.sub{color:var(--muted);margin:.25rem 0 2rem;}
	.row{display:flex;align-items:center;gap:var(--gap);margin-bottom:10px;}
	.name{flex:0 0 140px; overflow:hidden;text-overflow:ellipsis;white-space:nowrap;}
	.track{flex:1;height:24px;background:var(--bg);border:3px solid var(--line);overflow:hidden}
	.fill{display:block;height:100%;background:repeating-linear-gradient(90deg,var(--accent) 0 12px,var(--terra) 12px 15px);}
	.time{flex:0 0 72px;text-align:right;color:var(--muted);font-variant-numeric:tabular-nums;}
	@media(max-width:480px){.name{flex-basis:96px;}}
	h2{font-family:"Press Start 2P",monospace;font-size:.8rem;font-weight:400;margin:2.5rem 0 1rem;}
.habits{display:flex;flex-wrap:wrap;gap:8px;}
.habit{margin:0;}
.habit button{font:400 .6rem/1.4 "Press Start 2P",monospace;color:var(--muted);background:var(--surface);border:3px solid var(--line);border-radius:0;padding:12px 16px;cursor:pointer;box-shadow:3px 3px 0 rgba(10,6,14,.5);transition:transform .08s;}
.habit.done button{color:#2a1824;background:var(--accent);border-color:#2a1824;box-shadow:3px 3px 0 rgba(10,6,14,.5);}
.habit button:active{transform:translate(3px,3px);box-shadow:none;}.petals{position:fixed;inset:0;z-index:0;pointer-events:none;overflow:hidden;}
.petal{position:absolute;top:-6vh;width:14px;height:14px;image-rendering:pixelated;clip-path:polygon(50% 0,100% 50%,50% 100%,0 50%);animation:fall linear infinite;opacity:.8;}
@keyframes fall{0%{transform:translateY(-6vh) translateX(0) rotate(0deg);opacity:0}8%{opacity:.85}100%{transform:translateY(110vh) translateX(var(--drift,40px)) rotate(540deg);opacity:.7}}
`

type State struct {
	Time   map[string]map[string]int  `json:"time"`
	Habits map[string]map[string]bool `json:"habits"`
}
var (
	mu        sync.Mutex
	state     State
	habitList = []string{"Code 30 min", "Read", "Workout", "No late scroll"}
)

type appTime struct {
	name string
	secs int
}

func load() State {
	s := State{Time: map[string]map[string]int{}, Habits: map[string]map[string]bool{}}
	data, err := os.ReadFile(dataFile)
	if err != nil {
		return s // no file yet - Starts Fresh
	}
	json.Unmarshal(data, &s)
	if s.Time == nil {
		s.Time = map[string]map[string]int{}
	}
	if s.Habits == nil {
		s.Habits = map[string]map[string]bool{}
	}
	return s
}

func save(totals State) {
	data, err := json.Marshal(totals)
	if err != nil {
		fmt.Println("marshal error:", err)
		return
	}
	err = os.WriteFile(dataFile, data, 0644)
	if err != nil {
		fmt.Println("write error:", err)
	}
}

func activeApp() string {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return "(none)"
	}

	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return "(none)"
	}

	handle, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if handle == 0 {
		return "(unkown)"
	}
	defer procCloseHandle.Call(handle)

	buf := make([]uint16, 260)
	size := uint32(len(buf))
	ret, _, _ := procQueryFullProcessImageNameW.Call(
		handle,
		0,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if ret == 0 {
		return "(unkown)"
	}

	full := syscall.UTF16ToString(buf)
	parts := strings.Split(full, `\`)
	return parts[len(parts)-1]

}
func streak(habit string) int {
	count := 0
	day := time.Now()
	for{
		date := day.Format("2006-01-02") // creates the [date] info for if state.Habits[date] on line 136

		if state.Habits[date] != nil && state.Habits[date][habit]{ // adds 1 point to the stream unless broken 139 says if broken then break streak
			count++
			day = day.AddDate(0, 0, -1)
		} else {
			break
		}
	}
	return count	
}
func toggleHandler(w http.ResponseWriter, r *http.Request) {
	habit := r.FormValue("habit")
	today := time.Now().Format("2006-01-02")

	mu.Lock()
	if state.Habits[today] == nil {
		state.Habits[today] = map[string]bool{}
	}
	state.Habits[today][habit] = !state.Habits[today][habit]
	save(state)
	mu.Unlock()

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func track() {
	for {
		app := activeApp()
		today := time.Now().Format("2006-01-02")

		mu.Lock()
		if state.Time[today] == nil {
			state.Time[today] = make(map[string]int)
		}
		state.Time[today][app] += 2
		save(state)
		mu.Unlock()

		time.Sleep(2 * time.Second)
	}
}

func handler(w http.ResponseWriter, r *http.Request) {

	today := time.Now().Format("2006-01-02")

	mu.Lock()
	list := make([]appTime, 0, len(state.Time[today]))
	for name, secs := range state.Time[today] {
		list = append(list, appTime{name, secs})
	}
	done := map[string]bool{}
	for _, h := range habitList {
		done[h] = state.Habits[today][h]
	}
	streaks := map[string]int{}
	for _, h := range habitList{
		streaks[h] = streak(h)
	}
	mu.Unlock()

	sort.Slice(list, func(i, j int) bool { return list[i].secs > list[j].secs })
	max := 1
	if len(list) > 0 && list[0].secs > max {
		max = list[0].secs

	}

	fmt.Fprint(w, `<!doctype html><html lang="en"><head><meta charset="utf-8">`)
	fmt.Fprint(w, `<meta name="viewport" content="width=device-width,initial-scale=1">`)
	fmt.Fprint(w, `<link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/@fontsource/press-start-2p@5.0.0/index.css"><link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/@fontsource/vt323@5.0.0/index.css">`)
	fmt.Fprintf(w, `<style>%s</style></head><body>`, styleCSS)
	fmt.Fprint(w, `<div class="petals" id="petals"></div>`)

	fmt.Fprint(w, `<main><h1>Cadence</h1><p class="sub">Time Per App Today</p>`)
	for _, a := range list {
		pct := a.secs * 100 / max
		fmt.Fprintf(w,
			`<div class="row"><span class="name">%s</span><span class="track"><span class="fill" style="width:%d%%"></span></span><span class="time">%dm %02ds</span></div>`,
			a.name, pct, a.secs/60, a.secs%60)
	}

	fmt.Fprint(w, `<h2>Habits</h2><div class="habits">`)
	for _, h := range habitList {
		cls, mark := "habit", "○"
		if done[h] {
			cls, mark = "habit done", "✓"
		}

		streakTxt :=""
			if streaks[h] > 0 {
				streakTxt = fmt.Sprintf(" 🔥%d", streaks[h])
			}

		fmt.Fprintf(w,
			`<form method="post" action="/toggle" class="%s"><input type="hidden" name="habit" value="%s"><button type="submit">%s %s%s</button></form>`,
			cls, h, mark, h, streakTxt)
	}
		fmt.Fprint(w, `</div></main>`)
	fmt.Fprint(w, `<script>
const box=document.getElementById('petals');
const colors=['#c3a0cf','#a289c4','#b995b8','#e0a079','#e3bd82'];
for(let i=0;i<24;i++){
  const p=document.createElement('div');
  p.className='petal';
  const s=8+Math.floor(Math.random()*10);
  p.style.width=s+'px';p.style.height=s+'px';
  p.style.left=Math.random()*100+'vw';
  p.style.background=colors[Math.floor(Math.random()*colors.length)];
  p.style.setProperty('--drift',(Math.random()*160-40)+'px');
  const d=8+Math.random()*9;
  p.style.animationDuration=d+'s';
  p.style.animationDelay=(-Math.random()*d)+'s';
  box.appendChild(p);
}
</script>`)
	fmt.Fprintln(w, `</body></html>`)
}

func main() {
	state = load()
	go track()
	http.HandleFunc("/", handler)
	http.HandleFunc("/toggle", toggleHandler)
	fmt.Println("Cadence running at http://localhost:8080")
	http.ListenAndServe(":8080", nil)
}
