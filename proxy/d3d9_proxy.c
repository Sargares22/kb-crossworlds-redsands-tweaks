// Clean 32-bit pass-through d3d9.dll proxy for King's Bounty: Crossworlds (KBTweaks).
//
// Does NOT modify kb.exe on disk or in memory, and does NOT hook Direct3D calls.
// Forwards all 15 d3d9.dll exports straight to System32\d3d9.dll and runs two
// optional background helpers controlled by kbtweak.ini next to kb.exe:
//   [kbtweak]
//   borderless=1   ; strips window border/titlebar in windowed mode (~windowed 1),
//                  ; then brings the game window to the front once
//   shops=1        ; runs kbshops.exe after each save to refresh map shop hints
//   log=1          ; writes concise diagnostics to kbtweak.log
#define WIN32_LEAN_AND_MEAN
#ifndef _WIN32_WINNT
#define _WIN32_WINNT 0x0600 // QueryFullProcessImageNameW, PROCESS_QUERY_LIMITED_INFORMATION
#endif
#include <windows.h>
#include <objbase.h>
#include <shlobj.h>
#include <shobjidl.h>
#include <stdio.h>
#include <stdarg.h>
#include <string.h>

// Signature embedded in .rdata (checked by kbtweak.exe before overwriting/deleting d3d9.dll).
static const char kbtweak_proxy_sig[] = "KBTWEAK_D3D9_PROXY_V1";

typedef void *IDirect3D9;
typedef void *IDirect3D9Ex;
typedef DWORD D3DCOLOR;

static HMODULE g_real;
static FARPROC p_Create9, p_Create9Ex, p_PERF_Begin, p_PERF_End, p_PERF_Status, p_PERF_Repeat,
    p_PERF_Marker, p_PERF_Options, p_PERF_Region, p_ShaderValidator, p_PSGPError, p_PSGPSample,
    p_DebugLevel, p_DebugMute, p_MaxShim;

static char g_gamedir[MAX_PATH];
static FILE *g_log;
static CRITICAL_SECTION g_log_cs;

static void logp(const char *fmt, ...) {
    if (!g_log) return;
    EnterCriticalSection(&g_log_cs);
    va_list a;
    va_start(a, fmt);
    vfprintf(g_log, fmt, a);
    va_end(a);
    fflush(g_log);
    LeaveCriticalSection(&g_log_cs);
}

// ---- borderless fullscreen helper ----
typedef struct {
    DWORD pid;
    HWND  hwnd;
} bl_find_t;

static BOOL CALLBACK bl_enum_cb(HWND hwnd, LPARAM lp) {
    bl_find_t *f = (bl_find_t *)lp;
    DWORD pid = 0;
    GetWindowThreadProcessId(hwnd, &pid);
    if (pid != f->pid) return TRUE;
    if (!IsWindowVisible(hwnd)) return TRUE;
    if (GetWindow(hwnd, GW_OWNER) != NULL) return TRUE;
    if (GetWindowTextLengthW(hwnd) <= 0) return TRUE;
    RECT rc;
    if (!GetWindowRect(hwnd, &rc)) return TRUE;
    int w = rc.right - rc.left, h = rc.bottom - rc.top;
    if (w < 640 || h < 480) return TRUE;
    f->hwnd = hwnd;
    return FALSE;
}

// Registers the window with the taskbar. A window whose frame is stripped while it
// sits inactive behind another window can end up without a taskbar button.
static const GUID kb_CLSID_TaskbarList = {0x56FDF344, 0xFD6D, 0x11d0, {0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}};
static const GUID kb_IID_ITaskbarList = {0x56FDF342, 0xFD6D, 0x11d0, {0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90}};

static void bl_taskbar(HWND hwnd) {
    HRESULT hi = CoInitializeEx(NULL, COINIT_APARTMENTTHREADED);
    if (FAILED(hi) && hi != RPC_E_CHANGED_MODE) {
        logp("taskbar tab failed: CoInitializeEx 0x%08lx\n", (unsigned long)hi);
        return;
    }
    ITaskbarList *tl = NULL;
    HRESULT hr = CoCreateInstance(&kb_CLSID_TaskbarList, NULL, CLSCTX_INPROC_SERVER,
                                  &kb_IID_ITaskbarList, (void **)&tl);
    if (SUCCEEDED(hr) && tl) {
        hr = tl->lpVtbl->HrInit(tl);
        if (SUCCEEDED(hr)) hr = tl->lpVtbl->AddTab(tl, hwnd);
        tl->lpVtbl->Release(tl);
    }
    if (SUCCEEDED(hi)) CoUninitialize();
    if (SUCCEEDED(hr)) logp("taskbar tab ok\n");
    else logp("taskbar tab failed: 0x%08lx\n", (unsigned long)hr);
}

// Blinks the taskbar button until the user switches to the game. Used when the
// game must not or cannot take the focus.
static void bl_flash(HWND hwnd) {
    FLASHWINFO fi;
    memset(&fi, 0, sizeof fi);
    fi.cbSize = sizeof fi;
    fi.hwnd = hwnd;
    fi.dwFlags = FLASHW_TRAY | FLASHW_TIMERNOFG;
    FlashWindowEx(&fi);
}

// True when the foreground window belongs to the launch chain (Steam, its launcher
// WorkshopModSync.exe, the desktop or taskbar) or to the game itself. Then the user
// is waiting for the game, and taking the focus is what they expect.
static BOOL bl_fg_is_launcher(HWND fg) {
    if (!fg) return TRUE;
    DWORD pid = 0;
    GetWindowThreadProcessId(fg, &pid);
    if (pid == GetCurrentProcessId()) return TRUE;
    HANDLE ph = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, FALSE, pid);
    if (!ph) return FALSE;
    WCHAR path[MAX_PATH];
    DWORD n = MAX_PATH;
    BOOL ok = QueryFullProcessImageNameW(ph, 0, path, &n);
    CloseHandle(ph);
    if (!ok) return FALSE;
    const WCHAR *name = wcsrchr(path, L'\\');
    name = name ? name + 1 : path;
    static const WCHAR *const allow[] = {
        L"steam.exe", L"steamwebhelper.exe", L"WorkshopModSync.exe", L"explorer.exe",
    };
    for (size_t i = 0; i < sizeof allow / sizeof allow[0]; i++) {
        if (_wcsicmp(name, allow[i]) != 0) continue;
        if (_wcsicmp(name, L"explorer.exe") != 0) return TRUE;
        // For explorer.exe only the desktop and the taskbar count, not a folder window.
        WCHAR cls[64];
        if (!GetClassNameW(fg, cls, 64)) return FALSE;
        return _wcsicmp(cls, L"Progman") == 0 || _wcsicmp(cls, L"WorkerW") == 0 ||
               _wcsicmp(cls, L"Shell_TrayWnd") == 0 || _wcsicmp(cls, L"Shell_SecondaryTrayWnd") == 0;
    }
    return FALSE;
}

// Brings the game window to the front once per window, right after the frame is
// stripped. When the user clicks another window (usually Steam) during the 5-7 s
// startup, Windows opens the game window behind it, and a borderless window has
// no exclusive-fullscreen takeover to cover the screen.
static void bl_raise(HWND hwnd) {
    if (!IsWindow(hwnd) || IsIconic(hwnd)) return;
    HWND fg = GetForegroundWindow();
    if (fg == hwnd) return;
    if (!bl_fg_is_launcher(fg)) {
        // The user went to another program on purpose: do not take the focus.
        bl_flash(hwnd);
        logp("raise skipped: another program is in front\n");
        return;
    }
    DWORD me = GetCurrentThreadId();
    DWORD fgpid = 0;
    DWORD fgt = fg ? GetWindowThreadProcessId(fg, &fgpid) : 0;
    // Sharing input state with the foreground thread lets SetForegroundWindow
    // pass the foreground lock. Only for a live window of another process.
    BOOL att = fgt && fgt != me && fgpid != GetCurrentProcessId() && !IsHungAppWindow(fg) &&
               AttachThreadInput(me, fgt, TRUE);
    BOOL ok = SetForegroundWindow(hwnd);
    DWORD err = ok ? 0 : GetLastError();
    if (att) AttachThreadInput(me, fgt, FALSE);
    if (ok) {
        logp("raise ok\n");
    } else {
        bl_flash(hwnd);
        logp("raise failed (%lu), taskbar button flashes\n", err);
    }
}

static void bl_apply(HWND hwnd, BOOL *logged, HWND *raised) {
    if (!IsWindow(hwnd) || IsIconic(hwnd)) return;
    HMONITOR hm = MonitorFromWindow(hwnd, MONITOR_DEFAULTTONEAREST);
    if (!hm) return;
    MONITORINFO mi;
    mi.cbSize = sizeof mi;
    if (!GetMonitorInfoW(hm, &mi)) return;
    int mx = mi.rcMonitor.left, my = mi.rcMonitor.top;
    int mw = mi.rcMonitor.right - mi.rcMonitor.left;
    int mh = mi.rcMonitor.bottom - mi.rcMonitor.top;
    if (mw < 640 || mh < 480) return;

    LONG style = GetWindowLongW(hwnd, GWL_STYLE);
    LONG ex = GetWindowLongW(hwnd, GWL_EXSTYLE);
    RECT wr;
    if (!GetWindowRect(hwnd, &wr)) return;

    const LONG strip_style = WS_CAPTION | WS_THICKFRAME | WS_MINIMIZEBOX | WS_MAXIMIZEBOX | WS_SYSMENU | WS_BORDER | WS_DLGFRAME;
    const LONG strip_ex = WS_EX_DLGMODALFRAME | WS_EX_CLIENTEDGE | WS_EX_STATICEDGE | WS_EX_WINDOWEDGE;
    LONG new_style = (style & ~strip_style) | WS_POPUP;
    LONG new_ex = ex & ~strip_ex;
    // Add WS_EX_APPWINDOW only to a window whose frame we strip now, so that an
    // exclusive-fullscreen window (no frame bits) never counts as different.
    if (style & strip_style) new_ex |= WS_EX_APPWINDOW;

    BOOL style_diff = (new_style != style) || (new_ex != ex);
    BOOL rect_diff = (wr.left != mx || wr.top != my || (wr.right - wr.left) != mw || (wr.bottom - wr.top) != mh);
    if (!style_diff && !rect_diff) return;

    // Leave exclusive fullscreen untouched (already borderless WS_POPUP before we touched it).
    if ((style & strip_style) == 0 && !*logged) return;

    // Leave intentionally small windows untouched; convert near-desktop-sized windows.
    RECT cr;
    if (GetClientRect(hwnd, &cr)) {
        int cw = cr.right - cr.left, ch = cr.bottom - cr.top;
        if (!*logged && (cw < (mw * 85) / 100 || ch < (mh * 85) / 100)) return;
    }

    if (new_style != style) SetWindowLongW(hwnd, GWL_STYLE, new_style);
    if (new_ex != ex) SetWindowLongW(hwnd, GWL_EXSTYLE, new_ex);
    // SWP_ASYNCWINDOWPOS avoids cross-thread SendMessage stalls during D3D9 startup.
    UINT flags = SWP_FRAMECHANGED | SWP_NOOWNERZORDER | SWP_NOACTIVATE | SWP_SHOWWINDOW | SWP_ASYNCWINDOWPOS;
    if (GetForegroundWindow() != hwnd) flags |= SWP_NOZORDER;
    SetWindowPos(hwnd, HWND_TOP, mx, my, mw, mh, flags);
    if (!*logged) {
        *logged = TRUE;
        logp("borderless applied: %dx%d at (%d,%d)\n", mw, mh, mx, my);
    }
    // Once per window: a window that the game re-creates gets the same treatment.
    if (*raised != hwnd) {
        *raised = hwnd;
        // Wait (bounded) until the game thread has handled the queued style
        // change, so that the taskbar and the activation see the new window.
        DWORD_PTR res;
        SendMessageTimeoutW(hwnd, WM_NULL, 0, 0, SMTO_ABORTIFHUNG, 2000, &res);
        if (!IsWindow(hwnd)) return;
        bl_taskbar(hwnd);
        bl_raise(hwnd);
    }
}

static DWORD WINAPI borderless_watcher(LPVOID p) {
    (void)p;
    // Let Steam bootstrap and D3D9 CreateDevice finish cleanly before touching window styles.
    Sleep(2500);
    BOOL logged = FALSE;
    HWND raised = NULL;
    BOOL settled = FALSE;
    DWORD pid = GetCurrentProcessId();
    for (;;) {
        bl_find_t f = { pid, NULL };
        EnumWindows(bl_enum_cb, (LPARAM)&f);
        if (f.hwnd && !IsIconic(f.hwnd)) {
            if (!settled) {
                settled = TRUE;
                Sleep(500);
            }
            bl_apply(f.hwnd, &logged, &raised);
        }
        Sleep(logged ? 1000 : 250);
    }
    return 0;
}

// ---- shop data watcher ----
static BOOL sd_newest_save(const WCHAR *dir, FILETIME *ft) {
    WCHAR pat[MAX_PATH];
    _snwprintf(pat, MAX_PATH, L"%ls\\*.sav", dir);
    WIN32_FIND_DATAW fd;
    HANDLE h = FindFirstFileW(pat, &fd);
    if (h == INVALID_HANDLE_VALUE) return FALSE;
    BOOL any = FALSE;
    do {
        if (fd.cFileName[0] == L'$') continue;
        if (!any || CompareFileTime(&fd.ftLastWriteTime, ft) > 0) {
            *ft = fd.ftLastWriteTime;
            any = TRUE;
        }
    } while (FindNextFileW(h, &fd));
    FindClose(h);
    return any;
}

static DWORD WINAPI shop_watcher(LPVOID p) {
    (void)p;
    WCHAR docs[MAX_PATH], dir[MAX_PATH];
    if (FAILED(SHGetFolderPathW(NULL, CSIDL_PERSONAL, NULL, 0, docs))) return 0;
    _snwprintf(dir, MAX_PATH, L"%ls\\My Games\\Kings Bounty Crossworlds\\$save", docs);

    char exe[MAX_PATH], out[MAX_PATH], cmd[3 * MAX_PATH];
    snprintf(exe, sizeof exe, "%skbshops.exe", g_gamedir);
    snprintf(out, sizeof out, "%skbshops_data.lua", g_gamedir);
    if (GetFileAttributesA(exe) == INVALID_FILE_ATTRIBUTES) {
        logp("kbshops.exe not found, shop watcher idle\n");
        return 0;
    }

    FILETIME seen = { 0, 0 };
    for (;;) {
        FILETIME ft;
        if (sd_newest_save(dir, &ft) && CompareFileTime(&ft, &seen) != 0) {
            Sleep(1500); // let the game finish flushing the save
            seen = ft;
            snprintf(cmd, sizeof cmd, "\"%s\" -noopen -lua \"%s\"", exe, out);
            STARTUPINFOA si;
            memset(&si, 0, sizeof si);
            si.cb = sizeof si;
            PROCESS_INFORMATION pi;
            memset(&pi, 0, sizeof pi);
            if (CreateProcessA(exe, cmd, NULL, NULL, FALSE,
                               CREATE_NO_WINDOW | BELOW_NORMAL_PRIORITY_CLASS,
                               NULL, g_gamedir, &si, &pi)) {
                WaitForSingleObject(pi.hProcess, 60000);
                DWORD code = 1;
                GetExitCodeProcess(pi.hProcess, &code);
                CloseHandle(pi.hProcess);
                CloseHandle(pi.hThread);
                logp("shop data %s\n", code == 0 ? "updated" : "update FAILED");
            } else {
                logp("cannot run kbshops.exe (%lu)\n", GetLastError());
            }
        }
        Sleep(2000);
    }
    return 0;
}

// ---- pure pass-through d3d9 exports ----
IDirect3D9 *WINAPI px_Direct3DCreate9(UINT v) {
    return p_Create9 ? ((IDirect3D9 *(WINAPI *)(UINT))p_Create9)(v) : NULL;
}
HRESULT WINAPI px_Direct3DCreate9Ex(UINT v, IDirect3D9Ex **out) {
    return p_Create9Ex ? ((HRESULT (WINAPI *)(UINT, IDirect3D9Ex **))p_Create9Ex)(v, out) : E_NOTIMPL;
}
int WINAPI px_D3DPERF_BeginEvent(D3DCOLOR c, LPCWSTR n) {
    return p_PERF_Begin ? ((int (WINAPI *)(D3DCOLOR, LPCWSTR))p_PERF_Begin)(c, n) : 0;
}
int WINAPI px_D3DPERF_EndEvent(void) {
    return p_PERF_End ? ((int (WINAPI *)(void))p_PERF_End)() : 0;
}
DWORD WINAPI px_D3DPERF_GetStatus(void) {
    return p_PERF_Status ? ((DWORD (WINAPI *)(void))p_PERF_Status)() : 0;
}
BOOL WINAPI px_D3DPERF_QueryRepeatFrame(void) {
    return p_PERF_Repeat ? ((BOOL (WINAPI *)(void))p_PERF_Repeat)() : FALSE;
}
void WINAPI px_D3DPERF_SetMarker(D3DCOLOR c, LPCWSTR n) {
    if (p_PERF_Marker) ((void (WINAPI *)(D3DCOLOR, LPCWSTR))p_PERF_Marker)(c, n);
}
void WINAPI px_D3DPERF_SetOptions(DWORD o) {
    if (p_PERF_Options) ((void (WINAPI *)(DWORD))p_PERF_Options)(o);
}
void WINAPI px_D3DPERF_SetRegion(D3DCOLOR c, LPCWSTR n) {
    if (p_PERF_Region) ((void (WINAPI *)(D3DCOLOR, LPCWSTR))p_PERF_Region)(c, n);
}
void *WINAPI px_Direct3DShaderValidatorCreate9(void) {
    return p_ShaderValidator ? ((void *(WINAPI *)(void))p_ShaderValidator)() : NULL;
}
void WINAPI px_PSGPError(void *a, int b, unsigned c) {
    if (p_PSGPError) ((void (WINAPI *)(void *, int, unsigned))p_PSGPError)(a, b, c);
}
void WINAPI px_PSGPSampleTexture(void *a, unsigned b, float (*c)[4], unsigned d, float (*e)[4]) {
    if (p_PSGPSample) ((void (WINAPI *)(void *, unsigned, float (*)[4], unsigned, float (*)[4]))p_PSGPSample)(a, b, c, d, e);
}
void WINAPI px_DebugSetLevel(void) {
    if (p_DebugLevel) ((void (WINAPI *)(void))p_DebugLevel)();
}
void WINAPI px_DebugSetMute(void) {
    if (p_DebugMute) ((void (WINAPI *)(void))p_DebugMute)();
}
void WINAPI px_Direct3D9EnableMaximizedWindowedModeShim(int a) {
    if (p_MaxShim) ((void (WINAPI *)(int))p_MaxShim)(a);
}

BOOL WINAPI DllMain(HINSTANCE h, DWORD reason, LPVOID r) {
    (void)r;
    if (reason != DLL_PROCESS_ATTACH) return TRUE;
    DisableThreadLibraryCalls(h);
    InitializeCriticalSection(&g_log_cs);

    char path[MAX_PATH], ini[MAX_PATH], off[MAX_PATH];
    GetModuleFileNameA(h, path, MAX_PATH);
    char *s = strrchr(path, '\\');
    if (s) {
        s[1] = 0;
        snprintf(g_gamedir, sizeof g_gamedir, "%s", path);
    }
    snprintf(ini, sizeof ini, "%skbtweak.ini", g_gamedir);
    snprintf(off, sizeof off, "%skb_borderless.off", g_gamedir);

    int enable_log = GetPrivateProfileIntA("kbtweak", "log", 1, ini);
    int enable_bl  = GetPrivateProfileIntA("kbtweak", "borderless", 1, ini);
    int enable_sh  = GetPrivateProfileIntA("kbtweak", "shops", 1, ini);
    if (GetFileAttributesA(off) != INVALID_FILE_ATTRIBUTES) enable_bl = 0;

    if (enable_log) {
        char logpath[MAX_PATH];
        snprintf(logpath, sizeof logpath, "%skbtweak.log", g_gamedir);
        g_log = fopen(logpath, "w");
    }

    char sys[MAX_PATH];
    GetSystemDirectoryA(sys, MAX_PATH);
    strcat(sys, "\\d3d9.dll");
    g_real = LoadLibraryA(sys);
    if (!g_real) {
        logp("cannot load %s\n", sys);
        return FALSE;
    }

#define G(v, n) v = GetProcAddress(g_real, n)
    G(p_Create9, "Direct3DCreate9");
    G(p_Create9Ex, "Direct3DCreate9Ex");
    G(p_PERF_Begin, "D3DPERF_BeginEvent");
    G(p_PERF_End, "D3DPERF_EndEvent");
    G(p_PERF_Status, "D3DPERF_GetStatus");
    G(p_PERF_Repeat, "D3DPERF_QueryRepeatFrame");
    G(p_PERF_Marker, "D3DPERF_SetMarker");
    G(p_PERF_Options, "D3DPERF_SetOptions");
    G(p_PERF_Region, "D3DPERF_SetRegion");
    G(p_ShaderValidator, "Direct3DShaderValidatorCreate9");
    G(p_PSGPError, "PSGPError");
    G(p_PSGPSample, "PSGPSampleTexture");
    G(p_DebugLevel, "DebugSetLevel");
    G(p_DebugMute, "DebugSetMute");
    G(p_MaxShim, "Direct3D9EnableMaximizedWindowedModeShim");
#undef G

    logp("%s loaded (borderless=%d, shops=%d)\n", kbtweak_proxy_sig, enable_bl, enable_sh);
    if (enable_sh) CloseHandle(CreateThread(NULL, 0, shop_watcher, NULL, 0, NULL));
    if (enable_bl) CloseHandle(CreateThread(NULL, 0, borderless_watcher, NULL, 0, NULL));
    return TRUE;
}
