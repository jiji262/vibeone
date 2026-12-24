// 分享图和报告上的仓库链接,以及它的二维码。
// 链接是固定的,所以二维码直接存成点阵(版本 3、纠错 M),不为它带一个编码库。
// 换链接时用任意二维码工具按同样的版本重新生成 ROWS;annualRepoCode.test.mjs 会把点阵解码出来核对。
export const REPO_URL = "https://github.com/jiji262/vibeone";
export const REPO_LABEL = REPO_URL.replace("https://", "");

export const CODE_MODULES = 29;
// 四周要留的空白,单位是一个点;少了有的扫码软件认不出。
export const CODE_QUIET = 4;

// 一行一个十六进制数,最高位是最左边的点,1 是黑点。
const ROWS = `
  1fc0ef7f 104ff441 175ca25d 17516e5d 1753335d 10550d41 1fd5557f 00195400
  17c20e7c 05a9e371 1a41f810 1e9db60a 0feb6e0c 1a0013f1 016b2d9c 119957f2
  12440eac 1a9fdef5 1375f974 15b091c2 15494bf7 001f111f 1fc03b5c 10597713
  175029f6 1757df0f 175427fe 1048c1aa 1fd5ea74
`.trim().split(/\s+/).map((row) => parseInt(row, 16).toString(2).padStart(CODE_MODULES, "0"));

// 每行连着的黑点并成一条 [左, 上, 长]:画布和页面都照它画,是同一张图。
export const CODE_RUNS = ROWS.flatMap((row, top) =>
  [...row.matchAll(/1+/g)].map((run) => [run.index, top, run[0].length]));
