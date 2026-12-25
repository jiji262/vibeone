import { ref } from "vue";

// 分享图和报告选的图案、底色、带不带费用。离开年度回顾再回来还是选好的样子:要是隐藏了费用、回来又变回显示,
// 再更新一次链接就把费用发出去了。只在这次运行里记着。
export const annualLook = {
  figure: ref("rings"), // rings 或 feather
  theme: ref("night"), // night 或 day,与应用的主题无关
  showCost: ref(true),
};
