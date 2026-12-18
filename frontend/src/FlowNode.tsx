import { Handle, Position, type NodeProps } from '@xyflow/react'
import { GripVertical } from 'lucide-react'
import { StatusBadge } from './components'
import { nodePresentation } from './nodePresentation'
import { type CanvasNode } from './graph'

export function FlowNode({ data, selected }: NodeProps<CanvasNode>) {
  const config = data.definition
  const { Icon, label, description, type } = nodePresentation(config.type)
  const subtitle = data.status
    ? description
    : type === 'http'
      ? config.url || '配置请求地址'
      : type === 'llm'
        ? config.model || '使用后端默认模型'
        : description
  return (
    <div
      data-status={data.status}
      className={`flow-node ${selected ? 'selected' : ''} node-kind-${type}`}
    >
      {type !== 'start' && (
        <Handle
          type="target"
          position={Position.Left}
          aria-label="输入连接点"
        />
      )}
      <div className="flow-node-top">
        <span className="node-icon">
          <Icon size={17} aria-hidden />
        </span>
        <strong>{label}</strong>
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
      {type === 'if'
        ? (['true', 'false'] as const).map((branch, i) => (
            <Handle
              key={branch}
              id={branch}
              className={'branch-port ' + branch}
              style={{ top: i ? '76%' : '24%' }}
              type="source"
              position={Position.Right}
              aria-label={branch + ' 分支'}
            >
              <span>{i ? 'False' : 'True'}</span>
            </Handle>
          ))
        : type !== 'output' && (
            <Handle
              type="source"
              position={Position.Right}
              aria-label="输出连接点"
            />
          )}
    </div>
  )
}
