package store

import "time"

// hangGuardTimeout 只用于「必须完成」方向的挂起守卫:被守护的回归表现为永久阻塞,
// 预算大小只决定失败要等多久,不决定能否检出。不得拿它诱导超时——要等超时的断言
// 另设常量(见 common-mistakes「一个超时旋钮同时承担两个断言方向」)。
//
// 取值依据:被守护的窗口里有目录 fsync 与 SQLite 写事务。快照构建的 F_FULLFSYNC 去掉之前,
// 28 个测试进程加 6 路 F_FULLFSYNC 写入的压测下实测最长 1.79s;原先的 1s 守卫会误报。
const hangGuardTimeout = 10 * time.Second
