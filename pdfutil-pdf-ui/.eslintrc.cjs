// ESLint 配置：此前仓库只有 lint 脚本、无配置文件，npm run lint 直接报错。
// 先启用 Vue3 essential 规则集；视图组件为单字命名（Home/Layout 等），
// 关闭 multi-word-component-names 以免存量命名阻塞 CI，其余规则保持默认。
module.exports = {
  root: true,
  env: { browser: true, es2021: true },
  extends: ['plugin:vue/vue3-essential'],
  parserOptions: { ecmaVersion: 'latest', sourceType: 'module' },
  rules: {
    'vue/multi-word-component-names': 'off'
  }
};
