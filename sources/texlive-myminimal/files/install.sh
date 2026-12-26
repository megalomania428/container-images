#!/usr/bin/env bash
# cspell:ignore totcount latexmk
# cspell:ignore adjustbox cellspace enumitem etexcmds extsizes fontconfig fontspec
# cspell:ignore freefont infwarerr koma lipsum ltxcmds luaotfload luatex mtxrun multirow
# cspell:ignore nopageno numnameru numprint numspell oberdiek pdflscape pdfpages
# cspell:ignore polyglossia sourcesanspro sourceserifpro supertabular texlua tlmgr xetex
set -ueo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends fonts-freefont-otf less
_tl2024_repos=(
  'https://ftp.math.utah.edu/pub/tex/historic/systems/texlive/2024/tlnet-final/'
  'https://ftp.tu-chemnitz.de/pub/tug/historic/systems/texlive/2024/tlnet-final/'
  'https://pi.kwarc.info/historic/systems/texlive/2024/tlnet-final/'
  'https://mirrors.tuna.tsinghua.edu.cn/tex-historic-archive/systems/texlive/2024/tlnet-final/'
  'https://mirror.nju.edu.cn/tex-historic/systems/texlive/2024/tlnet-final/'
)
_repo_set=false
for _repo in "${_tl2024_repos[@]}"; do
  if tlmgr option repository "$_repo" && tlmgr update --self; then
    _repo_set=true
    break
  fi
done
if [[ "$_repo_set" == false ]]; then
  echo 'Error: All TeX Live repositories are unreachable' >&2
  exit 1
fi
tlmgr update --all
tlmgr install latexmk xetex sourceserifpro sourcesanspro polyglossia fontspec bookmark \
  koma-script graphics geometry soul infwarerr etexcmds enumitem xstring roboto \
  extsizes lipsum supertabular cellspace nopageno multirow numprint numspell \
  numnameru datetime2 pgf oberdiek ltxcmds tools hyphen-russian hyperref \
  datetime2-russian pdfpages pdflscape adjustbox totcount
tlmgr path add
# from https://gitlab.com/islandoftex/images/texlive/-/blob/master/Dockerfile
(
  luaotfload-tool -u ||
    true
)
(
  cp -vf "$(
    find /usr/local/texlive -name texlive-fontconfig.conf
  )" /etc/fonts/conf.d/09-texlive-fonts.conf ||
    true
)
install -m 0644 /files/99-source-pro-otf.conf /etc/fonts/conf.d/99-source-pro-otf.conf
fc-cache -fsv
if [ -f "/usr/bin/context" ]; then
  mtxrun --generate
  texlua /usr/bin/mtxrun.lua --luatex --generate
  context --make
  context --luatex --make
fi

# cleanup
apt-get clean
rm -Rf /usr/share/doc /usr/share/man /var/lib/apt/lists/* /root/.cache/pip /files
