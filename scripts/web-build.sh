# 在 node 容器里运行(见 Makefile 的 web 目标)
set -e
npm i -g --prefix /tmp/npm pnpm >/dev/null 2>&1
export PATH=/tmp/npm/bin:$PATH
cd /src/web
pnpm install --no-frozen-lockfile 2>&1 | tail -3
pnpm exec prettier --write . >/dev/null
pnpm tsc -b 2>&1 | tail -40
pnpm test 2>&1 | tail -40 || true
pnpm build 2>&1 | tail -8
