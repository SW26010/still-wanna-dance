import {Card} from '@fluentui/react-components';

// Emphasize whole sentences so conditions and limits stay with the main point.
const keyPhrases = [
  '软件许可不包含',
  '修改 Windows 的 hosts 文件', '关闭了自动恢复',
  '自动清理本地视频', '删除原文件需要', '不会进入回收站',
  '不会自动上传', '永久保留播放请求明细',
  '按现状提供', '不承担赔偿责任',
] as const;

export function TermsArticle({text}:{text:string}) {
  return <Card role="article" appearance="outline" size="large" className="terms-text" tabIndex={0} aria-label="完整使用条款">
    <div>{text.split(/(?<=[。\n])/).map((part,index)=>{
      if(/^\d+\. /.test(part))return <strong key={index} role="heading" aria-level={3}>{part}</strong>;
      if(keyPhrases.some(phrase=>part.includes(phrase)))return <strong key={index}>{part}</strong>;
      return part;
    })}</div>
  </Card>;
}
