// 插件源码里用到的模块声明：CSS Modules 与静态资源。由构建预设随包提供，插件在 tsconfig 的 types 里引用。
declare module '*.module.css' {
  const classes: Readonly<Record<string, string>>;
  export default classes;
}
declare module '*.css';
declare module '*.woff2' {
  const url: string;
  export default url;
}
