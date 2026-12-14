import { Handle, Position, type NodeProps } from '@xyflow/react'
import { Globe, Sparkles, GripVertical, Box } from 'lucide-react'
import { StatusBadge } from './components'
import { designNode, type CanvasNode } from './graph'

export function FlowNode({ data, selected }: NodeProps<CanvasNode>) {
  const config = data.definition
  const design = designNode(config.type)
  const isHTTP = config.type === 'http'
  const Icon = isHTTP ? Globe : config.type === 'llm' ? Sparkles : Box
  const subtitle = design
    ? '仅编排 · 后端暂不执行'
    : isHTTP
      ? config.url || '配置请求地址'
      : config.model || '使用后端默认模型'
  return (
    <div
      className={`flow-node ${selected ? 'selected' : ''} ${isHTTP ? 'http-node' : 'llm-node'}`}
    >
      <Handle type="target" position={Position.Left} aria-label="输入连接点" />
      <div className="flow-node-top">
        <span className="node-icon">
          <Icon size={17} />
        </span>
        <strong>
          {isHTTP
            ? 'HTTP 请求'
            : config.type === 'llm'
              ? '模型生成'
              : design?.label || config.type}
        </strong>
        <GripVertical className="node-grip" size={16} />
      </div>
      <div className="node-id" title={config.id}>
        {config.id}
      </div>
      <div className="node-subtitle" title={subtitle}>
        {subtitle}
      </div>
      {data.status && (
        <div className="node-state">
          <StatusBadge status={data.status} />
        </div>
      )}
      <Handle type="source" position={Position.Right} aria-label="输出连接点" />
    </div>
  )
}
