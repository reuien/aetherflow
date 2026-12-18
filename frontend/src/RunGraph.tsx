import { ReactFlow, Controls, Background } from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import { FlowNode } from './FlowNode'
import { arrange } from './graph'
import type { WorkflowNode, NodeSnapshot } from './types'
const nodeTypes = { workflow: FlowNode }
export default function RunGraph({
  nodes,
  state,
}: {
  nodes: WorkflowNode[]
  state: Record<string, NodeSnapshot> | null
}) {
  const graph = arrange({ nodes })
  for (const n of graph.nodes)
    n.data.status = state?.[n.id]?.status ?? 'PENDING'
  return (
    <div style={{ height: 320, minWidth: 0 }}>
      <ReactFlow
        {...graph}
        nodeTypes={nodeTypes}
        nodesDraggable={false}
        nodesConnectable={false}
        elementsSelectable={false}
        fitView
        minZoom={0.1}
        maxZoom={1.5}
        colorMode="dark"
        panOnScroll={false}
        zoomOnScroll={false}
      >
        <Background />
        <Controls showInteractive={false} />
      </ReactFlow>
    </div>
  )
}
