import os
import json
import csv
import queue
import shutil
import threading
import subprocess
import re
from pathlib import Path
import tkinter as tk
from tkinter import filedialog, messagebox, ttk
import yt_dlp
import concurrent.futures

AUDIO_EXTS = {'.mp3', '.flac', '.ogg', '.m4a', '.aac', '.wma', '.alac', '.aiff', '.m4b', '.wav', '.opus'}

def check_dependencies():
    return bool(shutil.which("ffmpeg") and shutil.which("ffprobe"))

class UltimateAudioSuite(tk.Tk):
    def __init__(self):
        super().__init__()
        self.title("Ultimate FFmpeg & yt-dlp Audio Suite")
        self.geometry("1000x750")
        
        if not check_dependencies():
            messagebox.showerror("Missing Dependencies", "FFmpeg or FFprobe not found in system PATH.")
            
        self.notebook = ttk.Notebook(self)
        self.notebook.pack(fill=tk.BOTH, expand=True, padx=10, pady=10)
        
        self.setup_downloader_tab()
        self.setup_converter_tab()
        self.setup_metadata_tab()
        self.setup_utilities_tab()

    # ==========================================
    # TAB 1: YT-DLP DOWNLOADER
    # ==========================================
    def setup_downloader_tab(self):
        frame = ttk.Frame(self.notebook, padding=15)
        self.notebook.add(frame, text="yt-dlp Downloader")
        
        self.dl_queue = queue.Queue()
        self.is_downloading = False

        ttk.Label(frame, text="URL:").pack(pady=5)
        self.url_var = tk.StringVar()
        ttk.Entry(frame, textvariable=self.url_var, width=60).pack()

        options_frame = ttk.Frame(frame)
        options_frame.pack(pady=10)
        
        ttk.Label(options_frame, text="Quality:").grid(row=0, column=0, padx=5)
        self.quality_var = tk.StringVar(value="720p")
        ttk.Combobox(options_frame, textvariable=self.quality_var, values=["720p", "1080p", "Highest"], state="readonly", width=10).grid(row=0, column=1, padx=5)
        
        self.embed_thumb_var = tk.BooleanVar(value=True)
        ttk.Checkbutton(options_frame, text="Embed Thumbnail (MP3 only)", variable=self.embed_thumb_var).grid(row=0, column=2, padx=15)

        btn_frame = ttk.Frame(frame)
        btn_frame.pack(pady=10)
        ttk.Button(btn_frame, text="Queue MP4", command=lambda: self.add_dl("mp4")).pack(side=tk.LEFT, padx=5)
        ttk.Button(btn_frame, text="Queue MKV", command=lambda: self.add_dl("mkv")).pack(side=tk.LEFT, padx=5)
        ttk.Button(btn_frame, text="Queue MP3", command=lambda: self.add_dl("mp3")).pack(side=tk.LEFT, padx=5)

        self.listbox = tk.Listbox(frame, height=12, width=80)
        self.listbox.pack(pady=10)
        self.dl_status_var = tk.StringVar(value="Idle")
        ttk.Label(frame, textvariable=self.dl_status_var, foreground="blue").pack()

    def add_dl(self, fmt):
        url = self.url_var.get().strip()
        if not url: return
        quality = self.quality_var.get()
        self.dl_queue.put((url, fmt, quality))
        self.listbox.insert(tk.END, f"[{fmt.upper()}] {url} ({quality})")
        self.url_var.set("")
        if not self.is_downloading:
            self.is_downloading = True
            threading.Thread(target=self.process_dl, daemon=True).start()

    def process_dl(self):
        while not self.dl_queue.empty():
            url, fmt, quality = self.dl_queue.get()
            self.after(0, self.dl_status_var.set, f"Downloading {fmt.upper()}...")
            self.after(0, lambda: self.listbox.itemconfig(0, {"bg": "lightgray"}))

            opts = {"outtmpl": "%(title)s.%(ext)s", "quiet": True, "noprogress": True}
            
            if fmt == "mp3":
                opts.update({"format": "bestaudio/best", "postprocessors": [{"key": "FFmpegExtractAudio", "preferredcodec": "mp3", "preferredquality": "320"}]})
                # YT-DLP thumbnail embedding option integration
                if self.embed_thumb_var.get():
                    opts["writethumbnail"] = True
                    opts["postprocessors"].extend([{"key": "EmbedThumbnail"}, {"key": "FFmpegMetadata"}])
            elif fmt == "mkv":
                opts.update({"format": "bestvideo+bestaudio/best", "merge_output_format": "mkv"})
            else:
                opts.update({"format": "bestvideo[ext=mp4]+bestaudio[ext=m4a]/best", "merge_output_format": "mp4"})

            try:
                with yt_dlp.YoutubeDL(opts) as ydl: ydl.download([url])
            except Exception as e: print(f"DL Error: {e}")

            self.after(0, lambda: self.listbox.delete(0))
            self.dl_queue.task_done()
        self.after(0, self.dl_status_var.set, "Idle")
        self.is_downloading = False

    # ==========================================
    # TAB 2: AUDIO CONVERTER
    # ==========================================
    def setup_converter_tab(self):
        frame = ttk.Frame(self.notebook, padding=15)
        self.notebook.add(frame, text="Batch Converter")

        self.src_dir = tk.StringVar()
        self.dst_dir = tk.StringVar()
        self.conv_mode = tk.StringVar(value="WAV") 

        # Directories
        src_frame = ttk.Frame(frame)
        src_frame.pack(fill=tk.X, pady=5)
        ttk.Label(src_frame, text="Source:").pack(side=tk.LEFT)
        ttk.Entry(src_frame, textvariable=self.src_dir, state='readonly').pack(side=tk.LEFT, fill=tk.X, expand=True, padx=5)
        ttk.Button(src_frame, text="Browse", command=lambda: self.src_dir.set(filedialog.askdirectory())).pack(side=tk.LEFT)

        dst_frame = ttk.Frame(frame)
        dst_frame.pack(fill=tk.X, pady=5)
        ttk.Label(dst_frame, text="Dest:   ").pack(side=tk.LEFT)
        ttk.Entry(dst_frame, textvariable=self.dst_dir, state='readonly').pack(side=tk.LEFT, fill=tk.X, expand=True, padx=5)
        ttk.Button(dst_frame, text="Browse", command=lambda: self.dst_dir.set(filedialog.askdirectory())).pack(side=tk.LEFT)

        # Options
        opts_frame = ttk.LabelFrame(frame, text="Conversion Options", padding=10)
        opts_frame.pack(fill=tk.X, pady=10)
        ttk.Radiobutton(opts_frame, text="CD-Compatible WAV (16-bit, 44.1kHz)", variable=self.conv_mode, value="WAV").pack(anchor=tk.W)
        ttk.Radiobutton(opts_frame, text="High Quality MP3 (VBR q:a 2)", variable=self.conv_mode, value="MP3").pack(anchor=tk.W)
        ttk.Radiobutton(opts_frame, text="Normalize Audio Volume (loudnorm)", variable=self.conv_mode, value="NORM").pack(anchor=tk.W)

        self.m3u_choice = tk.IntVar(value=1)
        m3u_frame = ttk.LabelFrame(frame, text="M3U Playlist Handling", padding=10)
        m3u_frame.pack(fill=tk.X, pady=5)
        ttk.Radiobutton(m3u_frame, text="Keep and update file extensions", variable=self.m3u_choice, value=1).pack(anchor=tk.W)
        ttk.Radiobutton(m3u_frame, text="Delete / Do not copy .m3u", variable=self.m3u_choice, value=2).pack(anchor=tk.W)

        self.conv_progress = ttk.Progressbar(frame, orient=tk.HORIZONTAL, mode='determinate')
        self.conv_progress.pack(fill=tk.X, pady=10)
        self.conv_status = tk.StringVar(value="Ready.")
        ttk.Label(frame, textvariable=self.conv_status).pack()

        ttk.Button(frame, text="Start Processing", command=self.start_conversion).pack(pady=10)

    def start_conversion(self):
        if not self.src_dir.get() or not self.dst_dir.get(): return
        threading.Thread(target=self.process_files, daemon=True).start()

    def process_files(self):
        src, dst = Path(self.src_dir.get()), Path(self.dst_dir.get())
        files_list = [os.path.join(r, f) for r, _, fs in os.walk(src) for f in fs]
        self.conv_progress['maximum'] = len(files_list)
        self.conv_progress['value'] = 0

        for count, file_path in enumerate(files_list, 1):
            src_file = Path(file_path)
            rel_path = src_file.relative_to(src)
            curr_dst = dst / rel_path.parent
            curr_dst.mkdir(parents=True, exist_ok=True)
            
            ext = src_file.suffix.lower()
            self.after(0, self.conv_status.set, f"Processing: {src_file.name}")

            if ext in AUDIO_EXTS:
                mode = self.conv_mode.get()
                out_ext = '.wav' if mode == "WAV" else ('.mp3' if mode == "MP3" else ext)
                out_file = curr_dst / (src_file.stem + out_ext)
                
                cmd = ['ffmpeg', '-y', '-i', str(src_file)]
                if mode == "WAV": cmd.extend(['-c:a', 'pcm_s16le', '-ar', '44100'])
                elif mode == "MP3": cmd.extend(['-c:a', 'libmp3lame', '-q:a', '2'])
                elif mode == "NORM": cmd.extend(['-af', 'loudnorm', '-c:a', 'aac', '-b:a', '192k'])
                cmd.append(str(out_file))
                
                subprocess.run(cmd, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            
            elif ext in {'.m3u', '.m3u8'}:
                if self.m3u_choice.get() == 1:
                    with open(src_file, 'r', errors='ignore') as f: content = f.read()
                    pat = r'\.(' + '|'.join(e.strip('.') for e in AUDIO_EXTS) + r')$'
                    repl = '.wav' if self.conv_mode.get() == "WAV" else '.mp3'
                    new_content = re.sub(pat, repl, content, flags=re.IGNORECASE | re.MULTILINE)
                    with open(curr_dst / src_file.name, 'w') as f: f.write(new_content)
            else:
                shutil.copy2(src_file, curr_dst / src_file.name)
            
            self.after(0, lambda c=count: self.conv_progress.configure(value=c))
            
        self.after(0, self.conv_status.set, "Conversion Complete!")

    # ==========================================
    # TAB 3: METADATA EDITOR
    # ==========================================
    def setup_metadata_tab(self):
        frame = ttk.Frame(self.notebook, padding=10)
        self.notebook.add(frame, text="Metadata Editor")

        top = ttk.Frame(frame)
        top.pack(fill=tk.X, pady=5)
        ttk.Button(top, text="Select Directory", command=self.load_metadata).pack(side=tk.LEFT)
        
        self.tree = ttk.Treeview(frame, columns=("select", "file", "artist", "album"), show="headings", height=10)
        for col, text in zip(self.tree["columns"], ["Edit?", "File Name", "Artist", "Album"]):
            self.tree.heading(col, text=text)
            self.tree.column(col, width=150)
        self.tree.pack(fill=tk.BOTH, expand=True, pady=5)
        self.tree.bind("<Double-1>", self.toggle_meta_select)

        bot = ttk.LabelFrame(frame, text="Batch Update", padding=10)
        bot.pack(fill=tk.X)
        
        ttk.Label(bot, text="Artist:").grid(row=0, column=0)
        self.meta_artist = ttk.Entry(bot)
        self.meta_artist.grid(row=0, column=1, padx=5, pady=2)
        
        ttk.Label(bot, text="Album:").grid(row=0, column=2)
        self.meta_album = ttk.Entry(bot)
        self.meta_album.grid(row=0, column=3, padx=5, pady=2)

        ttk.Button(bot, text="Apply Changes", command=self.apply_metadata).grid(row=1, column=0, columnspan=4, pady=10)

    def load_metadata(self):
        folder = filedialog.askdirectory()
        if not folder: return
        self.tree.delete(*self.tree.get_children())
        for root, _, files in os.walk(folder):
            for f in files:
                if f.lower().endswith(tuple(AUDIO_EXTS)):
                    path = os.path.join(root, f)
                    try:
                        res = subprocess.run(["ffprobe", "-v", "quiet", "-print_format", "json", "-show_format", path], capture_output=True, text=True)
                        tags = json.loads(res.stdout).get("format", {}).get("tags", {})
                        self.tree.insert("", tk.END, values=("YES", f, tags.get("artist", ""), tags.get("album", "")), tags=(path,))
                    except: pass

    def toggle_meta_select(self, event):
        item = self.tree.focus()
        if item:
            vals = list(self.tree.item(item, "values"))
            vals[0] = "NO" if vals[0] == "YES" else "YES"
            self.tree.item(item, values=vals)

    def apply_metadata(self):
        artist = self.meta_artist.get().strip()
        album = self.meta_album.get().strip()
        for item in self.tree.get_children():
            vals = self.tree.item(item, "values")
            if vals[0] == "YES":
                path = self.tree.item(item, "tags")[0]
                temp = path + ".tmp"
                cmd = ["ffmpeg", "-y", "-i", path, "-map_metadata", "0"]
                if artist: cmd.extend(["-metadata", f"artist={artist}"])
                if album: cmd.extend(["-metadata", f"album={album}"])
                cmd.extend(["-c", "copy", temp])
                
                subprocess.run(cmd, capture_output=True)
                if os.path.exists(temp):
                    shutil.move(temp, path)
        self.load_metadata() # Refresh

    # ==========================================
    # TAB 4: UTILITIES
    # ==========================================
    def setup_utilities_tab(self):
        frame = ttk.Frame(self.notebook, padding=15)
        self.notebook.add(frame, text="Utilities")

        # 1. Total Duration
        dur_frame = ttk.LabelFrame(frame, text="Calculate Total Duration", padding=10)
        dur_frame.pack(fill=tk.X, pady=5)
        ttk.Button(dur_frame, text="Select Folder & Calculate", command=self.calc_duration).pack()

        # 2. Tag from M3U
        m3u_frame = ttk.LabelFrame(frame, text="Tag Albums from M3U", padding=10)
        m3u_frame.pack(fill=tk.X, pady=5)
        ttk.Button(m3u_frame, text="Select Root Folder to Process", command=self.tag_m3u).pack()

        # 3. CSV Scraper
        scrape_frame = ttk.LabelFrame(frame, text="YouTube Playlist to CSV", padding=10)
        scrape_frame.pack(fill=tk.X, pady=5)
        ttk.Label(scrape_frame, text="Playlist URL:").pack()
        self.csv_url = tk.StringVar()
        ttk.Entry(scrape_frame, textvariable=self.csv_url, width=60).pack(pady=5)
        ttk.Button(scrape_frame, text="Scrape to CSV", command=self.scrape_csv).pack()

    def calc_duration(self):
        folder = filedialog.askdirectory()
        if not folder: return
        total = 0.0
        files = [os.path.join(r, f) for r, _, fs in os.walk(folder) for f in fs if not f.endswith(('.m3u', '.zip'))]
        
        def probe(p):
            try:
                res = subprocess.run(["ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", p], capture_output=True, text=True)
                return float(res.stdout.strip())
            except: return 0.0

        with concurrent.futures.ThreadPoolExecutor() as ex:
            for dur in ex.map(probe, files): total += dur
        messagebox.showinfo("Duration", f"Total Duration: {int(round(total))} seconds.")

    def tag_m3u(self):
        folder = filedialog.askdirectory()
        if not folder: return
        target = Path(folder)
        playlists = list(target.glob("*.m3u")) + list(target.glob("*.m3u8"))
        
        for m3u in playlists:
            album = m3u.stem
            with open(m3u, "r", errors="ignore") as f:
                tracks = [line.strip() for line in f if line.strip() and not line.startswith("#")]
            for idx, rel_path in enumerate(tracks, 1):
                track_path = (target / rel_path).resolve()
                if track_path.is_file():
                    temp = track_path.with_name(f".tmp_{track_path.name}")
                    cmd = ["ffmpeg", "-y", "-loglevel", "error", "-i", str(track_path), "-metadata", f"album={album}", "-metadata", f"track={idx}/{len(tracks)}", "-c", "copy", str(temp)]
                    subprocess.run(cmd)
                    if temp.exists(): temp.replace(track_path)
        messagebox.showinfo("Done", "M3U tagging complete.")

    def scrape_csv(self):
        url = self.csv_url.get().strip()
        if not url: return
        out_file = filedialog.asksaveasfilename(defaultextension=".csv", filetypes=[("CSV", "*.csv")])
        if not out_file: return
        
        def scrape():
            ydl_opts = {"extract_flat": True, "skip_download": True, "quiet": True}
            with open(out_file, mode="w", newline="", encoding="utf-8") as f:
                writer = csv.writer(f)
                writer.writerow(["Playlist Title", "Song Name", "Musicians", "Duration", "Song Link"])
                with yt_dlp.YoutubeDL(ydl_opts) as ydl:
                    info = ydl.extract_info(url, download=False)
                    pl_title = info.get("title", "Unknown")
                    for entry in info.get("entries", []):
                        if not entry: continue
                        writer.writerow([
                            pl_title, entry.get("title", "Unknown"), 
                            entry.get("artist") or entry.get("uploader") or "Unknown",
                            entry.get("duration", "N/A"), 
                            f"https://music.youtube.com/watch?v={entry.get('id')}" if entry.get('id') else "N/A"
                        ])
            messagebox.showinfo("Scrape Complete", f"Data exported to {out_file}")
            
        threading.Thread(target=scrape, daemon=True).start()

if __name__ == "__main__":
    app = UltimateAudioSuite()
    app.mainloop()
