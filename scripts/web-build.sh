# 在 node 容器里运行(见 Makefile 的 web 目标;镜像内已装 git 与 pnpm)
set -e
if [ -n "$GH_TOKEN" ]; then
  # 私有依赖(@star/ui)经 HTTPS 拉取时带上令牌;只在本进程的环境里生效
  export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0="url.https://x-access-token:${GH_TOKEN}@github.com/.insteadOf" GIT_CONFIG_VALUE_0="https://github.com/"
fi
cd /src/web
pnpm install --no-frozen-lockfile 2>&1 | tail -3
pnpm exec prettier --write . >/dev/null
pnpm tsc -b 2>&1 | tail -40
pnpm test 2>&1 | tail -40 || true
pnpm build 2>&1 | tail -8
