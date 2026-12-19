package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/http"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"syscall"

	"github.com/zserge/lorca"
)

type TransferJob struct {
	Engine     string `json:"engine"` // "rclone" or "rsync"
	Mode       string `json:"mode"`   // "sync", "copy", "move", "check"
	Source     string `json:"source"` // local path or remote:path
	Dest       string `json:"dest"`   // local path or remote:path
	DryRun     bool   `json:"dryRun"`
	DeleteDest bool   `json:"deleteDest"`
	Checksum   bool   `json:"checksum"`
	Compress   bool   `json:"compress"`
	FastList   bool   `json:"fastList"`
	Bandwidth  string `json:"bandwidth"` // e.g. "50" (MB/s)
	Transfers  int    `json:"transfers"` // e.g. 4
}

type EngineStatus struct {
	RcloneFound bool   `json:"rcloneFound"`
	RclonePath  string `json:"rclonePath"`
	RsyncFound  bool   `json:"rsyncFound"`
	RsyncPath   string `json:"rsyncPath"`
}

var (
	activeCmd  *exec.Cmd
	cmdMutex   sync.Mutex
	isTransfer bool
)

func main() {
	// 1. Start the local HTTP server on a random free port
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Printf("Error starting local server: %v\n", err)
		return
	}
	defer ln.Close()

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(uiHTML))
		}),
	}
	go srv.Serve(ln)

	appURL := fmt.Sprintf("http://%s", ln.Addr().String())

	// 2. Try launching Lorca; fallback seamlessly if no browser is installed
	chromePath := lorca.LocateChrome()
	if chromePath != "" {
		fmt.Printf("Starting SyncOne GUI via: %s\n", chromePath)
		ui, err := lorca.New(appURL, "", 1140, 750, "--app", "--class=syncone")
		if err == nil {
			defer ui.Close()

			// Bind backend methods
			ui.Bind("checkEngines", func() EngineStatus {
				status := EngineStatus{}
				if p, err := exec.LookPath("rclone"); err == nil {
					status.RcloneFound = true
					status.RclonePath = p
				}
				if p, err := exec.LookPath("rsync"); err == nil {
					status.RsyncFound = true
					status.RsyncPath = p
				}
				return status
			})

			ui.Bind("generateCommand", func(job TransferJob) string {
				return buildCommand(job)
			})

			ui.Bind("startTransfer", func(job TransferJob) {
				cmdMutex.Lock()
				if isTransfer {
					cmdMutex.Unlock()
					return
				}
				isTransfer = true
				cmdMutex.Unlock()

				args := buildArgs(job)
				cmdName := job.Engine

				cmdMutex.Lock()
				activeCmd = exec.Command(cmdName, args...)

				if runtime.GOOS == "windows" {
					attr := &syscall.SysProcAttr{}
					if f := reflect.ValueOf(attr).Elem().FieldByName("HideWindow"); f.IsValid() && f.CanSet() {
						f.SetBool(true)
					} else if f := reflect.ValueOf(attr).Elem().FieldByName("CreationFlags"); f.IsValid() && f.CanSet() {
						f.SetUint(0x08000000)
					}
					activeCmd.SysProcAttr = attr
				}

				stdout, err := activeCmd.StdoutPipe()
				if err != nil {
					isTransfer = false
					cmdMutex.Unlock()
					ui.Eval(fmt.Sprintf("onLog('Error creating pipe: %s\\n')", html.EscapeString(err.Error())))
					ui.Eval("onTransferFinished('Error')")
					return
				}
				activeCmd.Stderr = activeCmd.Stdout
				cmdMutex.Unlock()

				go func() {
					scanner := bufio.NewScanner(stdout)
					for scanner.Scan() {
						line := scanner.Text()
						escapedLine, _ := json.Marshal(line + "\n")
						ui.Eval(fmt.Sprintf("onLog(%s)", escapedLine))
					}
				}()

				cmdMutex.Lock()
				err = activeCmd.Start()
				cmdMutex.Unlock()

				if err != nil {
					cmdMutex.Lock()
					isTransfer = false
					cmdMutex.Unlock()
					ui.Eval(fmt.Sprintf("onLog('Error: Failed to start %s. Verify it is installed.\\n')", cmdName))
					ui.Eval("onTransferFinished('Failed to start')")
					return
				}

				go func() {
					cmdMutex.Lock()
					c := activeCmd
					cmdMutex.Unlock()

					waitErr := c.Wait()

					cmdMutex.Lock()
					isTransfer = false
					activeCmd = nil
					cmdMutex.Unlock()

					if waitErr != nil {
						ui.Eval(fmt.Sprintf("onTransferFinished('Completed with notice/error: %s')", html.EscapeString(waitErr.Error())))
					} else {
						ui.Eval("onTransferFinished('Sync completed successfully!')")
					}
				}()
			})

			ui.Bind("cancelTransfer", func() {
				cmdMutex.Lock()
				defer cmdMutex.Unlock()
				if activeCmd != nil && activeCmd.Process != nil {
					activeCmd.Process.Kill()
					isTransfer = false
					activeCmd = nil
					ui.Eval("onLog('\\n[Transfer Cancelled by User]\\n')")
					ui.Eval("onTransferFinished('Cancelled')")
				}
			})

			<-ui.Done()
			return
		}
	}

	// 3. Fallback: No Chrome found on machine, run as accessible headless local server
	fmt.Println("\n========================================================")
	fmt.Println(" SyncOne v1.0.2 — rclone & rsync Web GUI (Headless Mode)")
	fmt.Println("========================================================")
	fmt.Printf(" Open your browser to: \x1b[1;36m%s\x1b[0m\n", appURL)
	fmt.Println(" (Press Ctrl+C to stop the server)\n")

	// Wait forever (or until Ctrl+C)
	select {}
}

func buildCommand(job TransferJob) string {
	args := buildArgs(job)
	return fmt.Sprintf("%s %s", job.Engine, strings.Join(args, " "))
}

func buildArgs(job TransferJob) []string {
	var args []string
	if job.Engine == "rclone" {
		args = append(args, job.Mode, job.Source, job.Dest)
		args = append(args, "--progress")
		if job.DryRun {
			args = append(args, "--dry-run")
		}
		if job.Checksum {
			args = append(args, "--checksum")
		}
		if job.FastList {
			args = append(args, "--fast-list")
		}
		if job.Bandwidth != "" && job.Bandwidth != "0" {
			args = append(args, "--bwlimit", job.Bandwidth+"M")
		}
		args = append(args, fmt.Sprintf("--transfers=%d", job.Transfers))
	} else { // rsync
		var flags []string
		if job.Mode == "sync" {
			flags = append(flags, "-av", "--progress")
			if job.DeleteDest {
				flags = append(flags, "--delete")
			}
		} else if job.Mode == "copy" {
			flags = append(flags, "-av", "--progress")
		} else if job.Mode == "move" {
			flags = append(flags, "-av", "--progress", "--remove-source-files")
		} else {
			flags = append(flags, "-v", "--progress")
		}
		if job.DryRun {
			flags = append(flags, "--dry-run")
		}
		if job.Checksum {
			flags = append(flags, "--checksum")
		}
		if job.Compress {
			flags = append(flags, "--compress")
		}
		if job.Bandwidth != "" && job.Bandwidth != "0" {
			flags = append(flags, "--bwlimit="+job.Bandwidth+"000")
		}
		args = append(args, flags...)
		args = append(args, job.Source, job.Dest)
	}
	return args
}

const uiHTML = `<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <title>SyncOne</title>
    <script src="https://cdn.tailwindcss.com"></script>
    <style>
        body { background-color: #0b1120; font-family: system-ui, -apple-system, BlinkMacSystemFont, sans-serif; }
        ::-webkit-scrollbar { width: 8px; height: 8px; }
        ::-webkit-scrollbar-track { background: #0f172a; }
        ::-webkit-scrollbar-thumb { background: #334155; border-radius: 4px; }
        ::-webkit-scrollbar-thumb:hover { background: #475569; }
    </style>
</head>
<body class="text-slate-200 h-screen flex flex-col overflow-hidden select-none">
    <!-- Top Header -->
    <header class="bg-[#0f172a] border-b border-slate-800 px-6 py-3 flex items-center justify-between">
        <div class="flex items-center space-x-3">
            <div class="bg-blue-600 p-2 rounded-lg text-white font-bold text-lg flex items-center justify-center w-10 h-10 shadow-lg shadow-blue-500/20">
                ⇅
            </div>
            <div>
                <h1 class="text-lg font-bold text-white tracking-wide">SyncOne <span class="text-xs bg-slate-800 text-blue-400 px-2 py-0.5 rounded font-normal ml-2">v1.0.2</span></h1>
                <p class="text-xs text-slate-400">Single-File Portable rclone & rsync GUI • Lorca App</p>
            </div>
        </div>
        <div class="flex items-center space-x-3">
            <span id="rcloneBadge" class="text-xs bg-slate-900 border border-slate-800 text-slate-400 px-3 py-1.5 rounded-md flex items-center">
                rclone: checking...
            </span>
            <span id="rsyncBadge" class="text-xs bg-slate-900 border border-slate-800 text-slate-400 px-3 py-1.5 rounded-md flex items-center">
                rsync: checking...
            </span>
            <span class="text-xs bg-slate-800 text-slate-300 px-3 py-1.5 rounded-md">
                Active Jobs: <span id="activeJobsCount" class="font-bold">0</span>
            </span>
        </div>
    </header>

    <div class="flex flex-1 overflow-hidden">
        <!-- Sidebar Navigation -->
        <aside class="w-60 bg-[#0f172a]/90 border-r border-slate-800 p-4 flex flex-col justify-between">
            <div class="space-y-1">
                <button class="w-full text-left px-3 py-2.5 rounded-lg bg-blue-600/15 text-blue-400 font-medium flex items-center space-x-3 border border-blue-500/30">
                    <span>⚡</span> <span>New Transfer</span>
                </button>
                <button class="w-full text-left px-3 py-2.5 rounded-lg text-slate-400 hover:text-slate-200 hover:bg-slate-800/50 flex items-center space-x-3 transition">
                    <span>📁</span> <span>Remotes & Paths</span>
                </button>
                <button class="w-full text-left px-3 py-2.5 rounded-lg text-slate-400 hover:text-slate-200 hover:bg-slate-800/50 flex items-center space-x-3 transition">
                    <span>⚙️</span> <span>Global Settings</span>
                </button>
            </div>
            <div class="bg-slate-900/60 p-3.5 rounded-lg border border-slate-800/80">
                <p class="text-xs font-semibold text-slate-300">Lorca Single-File</p>
                <p class="text-[11px] text-slate-500 mt-1">Cross-platform, native speed, zero dependencies.</p>
            </div>
        </aside>

        <!-- Main Content Area -->
        <main class="flex-1 p-6 overflow-y-auto space-y-5">
            <!-- Engine Toggle -->
            <div class="flex items-center justify-between bg-slate-900/80 border border-slate-800 p-3 rounded-xl">
                <span class="text-sm font-semibold text-slate-300 ml-1">Engine Target:</span>
                <div class="flex space-x-2 bg-slate-950 p-1 rounded-lg border border-slate-800">
                    <button id="btn-rclone" onclick="setEngine('rclone')" class="px-4 py-1.5 rounded-md text-sm font-medium transition duration-150 bg-blue-600 text-white shadow-md">
                        ⚡ rclone (Cloud / S3)
                    </button>
                    <button id="btn-rsync" onclick="setEngine('rsync')" class="px-4 py-1.5 rounded-md text-sm font-medium transition duration-150 text-slate-400 hover:text-slate-200">
                        🐧 rsync (SSH / Local)
                    </button>
                </div>
            </div>

            <!-- Source & Destination Cards -->
            <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
                <div class="bg-[#131b2e] border border-slate-800/80 rounded-xl p-4 shadow-sm">
                    <label class="block text-xs font-semibold text-slate-400 uppercase tracking-wider mb-2">Source Path</label>
                    <input id="srcPath" type="text" value="./data" oninput="updateCmd()" class="w-full bg-slate-950 border border-slate-700/80 rounded-lg px-3 py-2 text-sm text-slate-200 focus:outline-none focus:border-blue-500">
                    <p class="text-[11px] text-slate-500 mt-1.5">Local folder path or remote (e.g. s3:my-bucket)</p>
                </div>

                <div class="bg-[#131b2e] border border-slate-800/80 rounded-xl p-4 shadow-sm">
                    <label class="block text-xs font-semibold text-slate-400 uppercase tracking-wider mb-2">Destination Path</label>
                    <input id="destPath" type="text" value="s3:my-backups/archive" oninput="updateCmd()" class="w-full bg-slate-950 border border-slate-700/80 rounded-lg px-3 py-2 text-sm text-slate-200 focus:outline-none focus:border-blue-500">
                    <p class="text-[11px] text-slate-500 mt-1.5">Remote alias or target folder path</p>
                </div>
            </div>

            <!-- Operation Mode & Parameters -->
            <div class="bg-[#131b2e] border border-slate-800/80 rounded-xl p-5 space-y-4">
                <div>
                    <span class="block text-xs font-semibold text-slate-400 uppercase tracking-wider mb-2">Operation Mode</span>
                    <div class="flex flex-wrap gap-2">
                        <button id="mode-sync" onclick="setMode('sync')" class="px-4 py-2 rounded-lg text-xs font-semibold bg-blue-600 text-white border border-blue-500">Sync (Mirror)</button>
                        <button id="mode-copy" onclick="setMode('copy')" class="px-4 py-2 rounded-lg text-xs font-semibold bg-slate-950 text-slate-400 hover:text-slate-200 border border-slate-800">Copy</button>
                        <button id="mode-move" onclick="setMode('move')" class="px-4 py-2 rounded-lg text-xs font-semibold bg-slate-950 text-slate-400 hover:text-slate-200 border border-slate-800">Move</button>
                        <button id="mode-check" onclick="setMode('check')" class="px-4 py-2 rounded-lg text-xs font-semibold bg-slate-950 text-slate-400 hover:text-slate-200 border border-slate-800">Check (Dry-Run)</button>
                    </div>
                </div>

                <!-- Flag Toggles Grid -->
                <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4 pt-2">
                    <label class="flex items-center space-x-2.5 cursor-pointer">
                        <input type="checkbox" id="flagDryRun" onchange="updateCmd()" class="rounded bg-slate-950 border-slate-700 text-blue-600 focus:ring-0 w-4 h-4">
                        <span class="text-xs text-slate-300">Simulation / Dry Run</span>
                    </label>
                    <label class="flex items-center space-x-2.5 cursor-pointer">
                        <input type="checkbox" id="flagDelete" checked onchange="updateCmd()" class="rounded bg-slate-950 border-slate-700 text-blue-600 focus:ring-0 w-4 h-4">
                        <span class="text-xs text-slate-300">Delete on destination (--delete)</span>
                    </label>
                    <label class="flex items-center space-x-2.5 cursor-pointer">
                        <input type="checkbox" id="flagChecksum" checked onchange="updateCmd()" class="rounded bg-slate-950 border-slate-700 text-blue-600 focus:ring-0 w-4 h-4">
                        <span class="text-xs text-slate-300">Checksum validation (--checksum)</span>
                    </label>
                    <label class="flex items-center space-x-2.5 cursor-pointer">
                        <input type="checkbox" id="flagCompress" checked onchange="updateCmd()" class="rounded bg-slate-950 border-slate-700 text-blue-600 focus:ring-0 w-4 h-4">
                        <span class="text-xs text-slate-300">Compress transfers (-z)</span>
                    </label>
                    <label class="flex items-center space-x-2.5 cursor-pointer">
                        <input type="checkbox" id="flagFastList" checked onchange="updateCmd()" class="rounded bg-slate-950 border-slate-700 text-blue-600 focus:ring-0 w-4 h-4">
                        <span class="text-xs text-slate-300">Fast List optimization</span>
                    </label>
                </div>

                <!-- Limits -->
                <div class="grid grid-cols-1 md:grid-cols-2 gap-4 pt-2 border-t border-slate-800/60">
                    <div>
                        <label class="block text-[11px] text-slate-400 mb-1">Bandwidth Limit (MB/s):</label>
                        <div class="flex items-center space-x-3">
                            <input type="range" id="bwSlider" min="0" max="100" value="50" oninput="document.getElementById('bwValue').value = this.value; updateCmd();" class="w-full accent-blue-500">
                            <input type="text" id="bwValue" value="50" oninput="document.getElementById('bwSlider').value = this.value; updateCmd();" class="w-14 text-center bg-slate-950 border border-slate-700 rounded py-1 text-xs text-slate-200">
                            <span class="text-xs text-slate-400">MB/s</span>
                        </div>
                    </div>
                    <div>
                        <label class="block text-[11px] text-slate-400 mb-1">Concurrent Transfers:</label>
                        <select id="threads" onchange="updateCmd()" class="bg-slate-950 border border-slate-700 rounded px-2 py-1 text-xs text-slate-200 focus:outline-none focus:border-blue-500">
                            <option value="1">1 thread</option>
                            <option value="2">2 threads</option>
                            <option value="4" selected>4 threads</option>
                            <option value="8">8 threads</option>
                            <option value="16">16 threads</option>
                        </select>
                    </div>
                </div>
            </div>

            <!-- Command Preview -->
            <div class="bg-slate-950 border border-slate-800 rounded-xl p-3.5 font-mono text-xs text-slate-300 relative">
                <span class="absolute top-2 right-3 text-[10px] text-slate-500 uppercase tracking-wider">CLI Command</span>
                <div class="text-blue-400 pr-16 break-all" id="cmdPreview">...</div>
            </div>

            <!-- Terminal / Stream Log -->
            <div class="bg-slate-950 border border-slate-800 rounded-xl flex flex-col h-40">
                <div class="bg-slate-900 border-b border-slate-800 px-4 py-1.5 flex justify-between items-center text-xs font-semibold text-slate-400">
                    <span>Live Output Log</span>
                    <button onclick="clearLog()" class="hover:text-slate-200 transition">Clear Log</button>
                </div>
                <pre id="logConsole" class="p-3 text-[11px] font-mono text-slate-300 overflow-y-auto flex-1 whitespace-pre-wrap select-text">Ready to transfer.</pre>
            </div>

            <!-- Bottom Actions -->
            <div class="flex items-center justify-between bg-slate-900/40 p-1">
                <div id="statusIndicator" class="text-xs text-slate-400">Status: Idle</div>
                <div class="flex space-x-3">
                    <button id="btnStop" onclick="cancelTransfer()" disabled class="px-5 py-2.5 rounded-lg text-sm font-semibold bg-slate-800 text-slate-400 cursor-not-allowed transition">
                        Stop
                    </button>
                    <button id="btnStart" onclick="startSync()" class="px-7 py-2.5 rounded-lg text-sm font-semibold bg-emerald-600 hover:bg-emerald-500 text-white shadow-lg shadow-emerald-600/20 transition">
                        ▶ Start Sync
                    </button>
                </div>
            </div>
        </main>
    </div>

    <script>
        let currentEngine = 'rclone';
        let currentMode = 'sync';

        function setEngine(engine) {
            currentEngine = engine;
            document.getElementById('btn-rclone').className = engine === 'rclone' ? 'px-4 py-1.5 rounded-md text-sm font-medium transition bg-blue-600 text-white shadow-md' : 'px-4 py-1.5 rounded-md text-sm font-medium transition text-slate-400 hover:text-slate-200';
            document.getElementById('btn-rsync').className = engine === 'rsync' ? 'px-4 py-1.5 rounded-md text-sm font-medium transition bg-blue-600 text-white shadow-md' : 'px-4 py-1.5 rounded-md text-sm font-medium transition text-slate-400 hover:text-slate-200';
            updateCmd();
        }

        function setMode(mode) {
            currentMode = mode;
            ['sync', 'copy', 'move', 'check'].forEach(m => {
                const btn = document.getElementById('mode-' + m);
                if (m === mode) {
                    btn.className = 'px-4 py-2 rounded-lg text-xs font-semibold bg-blue-600 text-white border border-blue-500';
                } else {
                    btn.className = 'px-4 py-2 rounded-lg text-xs font-semibold bg-slate-950 text-slate-400 hover:text-slate-200 border border-slate-800';
                }
            });
            updateCmd();
        }

        function getJob() {
            return {
                engine: currentEngine,
                mode: currentMode,
                source: document.getElementById('srcPath').value,
                dest: document.getElementById('destPath').value,
                dryRun: document.getElementById('flagDryRun').checked,
                deleteDest: document.getElementById('flagDelete').checked,
                checksum: document.getElementById('flagChecksum').checked,
                compress: document.getElementById('flagCompress').checked,
                fastList: document.getElementById('flagFastList').checked,
                bandwidth: document.getElementById('bwValue').value,
                transfers: parseInt(document.getElementById('threads').value, 10)
            };
        }

        function updateCmd() {
            generateCommand(getJob()).then(cmd => {
                document.getElementById('cmdPreview').innerText = cmd;
            });
        }

        function clearLog() {
            document.getElementById('logConsole').innerText = '';
        }

        function onLog(text) {
            const consoleEl = document.getElementById('logConsole');
            consoleEl.innerText += text;
            consoleEl.scrollTop = consoleEl.scrollHeight;
        }

        function onTransferFinished(status) {
            document.getElementById('statusIndicator').innerText = "Status: " + status;
            document.getElementById('activeJobsCount').innerText = "0";
            const btnStart = document.getElementById('btnStart');
            const btnStop = document.getElementById('btnStop');
            btnStart.disabled = false;
            btnStart.className = "px-7 py-2.5 rounded-lg text-sm font-semibold bg-emerald-600 hover:bg-emerald-500 text-white shadow-lg shadow-emerald-600/20 transition";
            btnStop.disabled = true;
            btnStop.className = "px-5 py-2.5 rounded-lg text-sm font-semibold bg-slate-800 text-slate-400 cursor-not-allowed transition";
        }

        function startSync() {
            clearLog();
            onLog("Initializing transfer...\n");
            document.getElementById('statusIndicator').innerText = "Status: Transfer Running...";
            document.getElementById('activeJobsCount').innerText = "1";

            const btnStart = document.getElementById('btnStart');
            const btnStop = document.getElementById('btnStop');
            btnStart.disabled = true;
            btnStart.className = "px-7 py-2.5 rounded-lg text-sm font-semibold bg-slate-800 text-slate-500 cursor-not-allowed transition";
            btnStop.disabled = false;
            btnStop.className = "px-5 py-2.5 rounded-lg text-sm font-semibold bg-red-600 hover:bg-red-500 text-white transition";

            startTransfer(getJob());
        }

        window.onload = function() {
            checkEngines().then(status => {
                const rcloneEl = document.getElementById('rcloneBadge');
                if (status.rcloneFound) {
                    rcloneEl.innerHTML = '<span class="w-2 h-2 rounded-full bg-emerald-400 mr-2"></span> rclone: Ready';
                    rcloneEl.className = "text-xs bg-emerald-950/50 border border-emerald-800 text-emerald-400 px-3 py-1.5 rounded-md flex items-center";
                } else {
                    rcloneEl.innerHTML = '<span class="w-2 h-2 rounded-full bg-amber-400 mr-2"></span> rclone: Missing';
                    rcloneEl.className = "text-xs bg-amber-950/50 border border-amber-800 text-amber-400 px-3 py-1.5 rounded-md flex items-center";
                }

                const rsyncEl = document.getElementById('rsyncBadge');
                if (status.rsyncFound) {
                    rsyncEl.innerHTML = '<span class="w-2 h-2 rounded-full bg-emerald-400 mr-2"></span> rsync: Ready';
                    rsyncEl.className = "text-xs bg-emerald-950/50 border border-emerald-800 text-emerald-400 px-3 py-1.5 rounded-md flex items-center";
                } else {
                    rsyncEl.innerHTML = '<span class="w-2 h-2 rounded-full bg-amber-400 mr-2"></span> rsync: Missing';
                    rsyncEl.className = "text-xs bg-amber-950/50 border border-amber-800 text-amber-400 px-3 py-1.5 rounded-md flex items-center";
                }
            });
            updateCmd();
        };
    </script>
</body>
</html>`
