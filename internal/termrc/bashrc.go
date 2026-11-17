// Package termrc provides a shared interactive shell profile for panel terminals.
package termrc

import "encoding/base64"

// BashRC enables colored ls/grep and a clearer prompt inside panel terminals.
const BashRC = `# LitePanel terminal profile
[ -f /etc/bash.bashrc ] && . /etc/bash.bashrc
[ -f "$HOME/.bashrc" ] && . "$HOME/.bashrc"

export TERM="${TERM:-xterm-256color}"
export COLORTERM="${COLORTERM:-truecolor}"
export LANG="${LANG:-C.UTF-8}"

# dir=blue, link=cyan, exec=green, archive=red, image=magenta, source=yellow
export LS_COLORS='di=1;34:ln=1;36:so=1;35:pi=33:ex=1;32:bd=1;33:cd=1;33:su=1;31:sg=1;31:tw=1;34:ow=1;34:*.tar=1;31:*.tgz=1;31:*.arc=1;31:*.arj=1;31:*.taz=1;31:*.lha=1;31:*.lz4=1;31:*.lzh=1;31:*.lzma=1;31:*.tlz=1;31:*.txz=1;31:*.tzo=1;31:*.t7z=1;31:*.zip=1;31:*.z=1;31:*.dz=1;31:*.gz=1;31:*.lrz=1;31:*.lz=1;31:*.lzo=1;31:*.xz=1;31:*.zst=1;31:*.tzst=1;31:*.bz2=1;31:*.bz=1;31:*.tbz=1;31:*.tbz2=1;31:*.tz=1;31:*.deb=1;31:*.rpm=1;31:*.jar=1;31:*.war=1;31:*.ear=1;31:*.sar=1;31:*.rar=1;31:*.alz=1;31:*.ace=1;31:*.zoo=1;31:*.cpio=1;31:*.7z=1;31:*.rz=1;31:*.cab=1;31:*.jpg=1;35:*.jpeg=1;35:*.mjpg=1;35:*.mjpeg=1;35:*.gif=1;35:*.bmp=1;35:*.pbm=1;35:*.pgm=1;35:*.ppm=1;35:*.tga=1;35:*.xbm=1;35:*.xpm=1;35:*.tif=1;35:*.tiff=1;35:*.png=1;35:*.svg=1;35:*.svgz=1;35:*.mng=1;35:*.pcx=1;35:*.mov=1;35:*.mpg=1;35:*.mpeg=1;35:*.m2v=1;35:*.mkv=1;35:*.webm=1;35:*.webp=1;35:*.ogm=1;35:*.mp4=1;35:*.m4v=1;35:*.mp4v=1;35:*.vob=1;35:*.qt=1;35:*.nuv=1;35:*.wmv=1;35:*.asf=1;35:*.rm=1;35:*.rmvb=1;35:*.flc=1;35:*.avi=1;35:*.fli=1;35:*.flv=1;35:*.gl=1;35:*.dl=1;35:*.xcf=1;35:*.xwd=1;35:*.yuv=1;35:*.cgm=1;35:*.emf=1;35:*.ogv=1;35:*.ogx=1;35:*.aac=1;36:*.au=1;36:*.flac=1;36:*.m4a=1;36:*.mid=1;36:*.midi=1;36:*.mka=1;36:*.mp3=1;36:*.mpc=1;36:*.ogg=1;36:*.ra=1;36:*.wav=1;36:*.oga=1;36:*.opus=1;36:*.spx=1;36:*.xspf=1;36:*.c=01;33:*.cc=01;33:*.cpp=01;33:*.h=01;33:*.hpp=01;33:*.go=01;33:*.rs=01;33:*.py=01;33:*.js=01;33:*.ts=01;33:*.jsx=01;33:*.tsx=01;33:*.java=01;33:*.rb=01;33:*.php=01;33:*.sh=01;32:*.bash=01;32:*.zsh=01;32:*.fish=01;32:*.md=01;37:*.txt=00:*.log=00;37:*.json=01;33:*.yaml=01;33:*.yml=01;33:*.toml=01;33:*.xml=01;33:*.html=01;33:*.css=01;33:*.conf=01;37:*.cfg=01;37:*.ini=01;37'

if command -v dircolors >/dev/null 2>&1; then
  eval "$(dircolors -b 2>/dev/null)" || true
fi

alias ls='ls --color=auto'
alias ll='ls -lah --color=auto'
alias la='ls -lah --color=auto'
alias l='ls -lah --color=auto'
alias grep='grep --color=auto'
alias egrep='egrep --color=auto'
alias fgrep='fgrep --color=auto'
alias diff='diff --color=auto'

case "$TERM" in
  xterm*|screen*|tmux*|linux*|vt*)
    PS1='\[\e[1;32m\]\u@\h\[\e[0m\]:\[\e[1;34m\]\w\[\e[0m\]\$ '
    ;;
esac
`

func shellStartup(sh string) []string {
	b64 := base64.StdEncoding.EncodeToString([]byte(BashRC))
	// 外层必须用 sh：Docker ExecCreate 在二进制不存在时仍会成功，失败发生在启动瞬间，
	// 所以不能先 Create bash。alpine 等精简镜像通常只有 sh/ash。
	script := "echo " + b64 + " | base64 -d > /tmp/.litepanel_term.rc 2>/dev/null || true; " +
		"if command -v bash >/dev/null 2>&1; then " +
		"if [ -f /tmp/.litepanel_term.rc ]; then exec bash --rcfile /tmp/.litepanel_term.rc -i; fi; " +
		"exec bash -i; " +
		"fi; " +
		"if [ -x /bin/bash ]; then " +
		"if [ -f /tmp/.litepanel_term.rc ]; then exec /bin/bash --rcfile /tmp/.litepanel_term.rc -i; fi; " +
		"exec /bin/bash -i; " +
		"fi; " +
		"export PS1='\\$ '; " +
		"exec " + sh + " -i"
	return []string{sh, "-c", script}
}

// ShellStartup 用 sh 启动，有 bash 则切到彩色 bash，否则留在 sh。
func ShellStartup() []string {
	return shellStartup("sh")
}

// ShellStartupAbs 是 /bin/sh 变体。
func ShellStartupAbs() []string {
	return shellStartup("/bin/sh")
}

// BashStartup 保留旧名，行为与 ShellStartup 相同。
func BashStartup() []string {
	return ShellStartup()
}

// BashStartupAbs 保留旧名，行为与 ShellStartupAbs 相同。
func BashStartupAbs() []string {
	return ShellStartupAbs()
}

// Env returns terminal-related environment variables.
func Env() []string {
	return []string{
		"TERM=xterm-256color",
		"LANG=C.UTF-8",
		"COLORTERM=truecolor",
	}
}
