import {
  PlayCircle,
  TextCursorInput,
  Flag,
  Box,
  Funnel,
  GitBranch,
  GitMerge,
  Globe,
  ScanText,
  Sparkles,
} from 'lucide-react'
import { designNodes } from './graph'

const dataStyles = {
  extract: { Icon: ScanText, description: '按路径取字段' },
  if: { Icon: GitBranch, description: '按真假选择路径' },
  filter: { Icon: Funnel, description: '判断条件是否匹配' },
  merge: { Icon: GitMerge, description: '汇总多路结果' },
}

export const nodePalette = [
  {
    type: 'start',
    label: '开始',
    Icon: PlayCircle,
    description: '声明输入参数',
  },
  {
    type: 'template',
    label: '文本模板',
    Icon: TextCursorInput,
    description: '插入变量生成文本',
  },
  { type: 'output', label: '输出', Icon: Flag, description: '指定最终结果' },
  {
    type: 'llm',
    label: '模型生成',
    Icon: Sparkles,
    description: '用提示词生成内容',
  },
  {
    type: 'http',
    label: 'HTTP 请求',
    Icon: Globe,
    description: '调用外部接口',
  },
  ...designNodes.map(({ type, label }) => ({
    type,
    label,
    ...dataStyles[type],
  })),
]

export function nodePresentation(type: string) {
  return (
    nodePalette.find(
      (item) => item.type === (type === 'transform' ? 'extract' : type),
    ) ?? { type, label: type, Icon: Box, description: '查看节点配置' }
  )
}
