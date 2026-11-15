// 反例（验证 7 复核后补）：故意写错的插件代码。类型检查只靠 tarball 里的 .d.ts，下面两处都必须报错；
// 不报错就说明检查没有用到这些声明（例如解析成了 any）。
import { useScope } from '@matrspace/sdk';
import { Button } from '@matrspace/ui';

export default function Bad() {
  const { scope } = useScope();
  // 应报 TS2339：Scope 是按 kind 区分的联合类型，平台作用域上没有 cluster
  const cluster: string = scope.cluster;
  // 应报 TS2322：宿主组件不接受 className（ButtonProps 去掉了 className 与 style）
  return <Button className="x">{cluster}</Button>;
}
