import { useEffect } from 'react'
import {
  useReactFlow,
  useNodesInitialized,
  ReactFlow,
  Controls,
  Background,
} from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import { FlowNode } from './FlowNode'
import { arrange } from './graph'
import type { WorkflowNode, NodeSnapshot } from './types'
const nodeTypes = { workflow: FlowNode }
type Focus = { id: string }
function ZoomToNode({ focus }: { focus?: Focus }) {
  const ready = useNodesInitialized()
  const { fitView, getNode } = useReactFlow()
  useEffect(() => {
    if (ready && focus && getNode(focus.id))
      void fitView({
        nodes: [{ id: focus.id }],
        maxZoom: 1,
        padding: 0.3,
        duration: 230,
      })
  }, [ready, focus, fitView, getNode])
  return null
}
export default function RunGraph({
  nodes,
  state,
  focus,
  locate,
}: {
  focus?: Focus
  locate: (id: string) => void
  nodes: WorkflowNode[]
  state: Record<string, NodeSnapshot> | null
}) {
  const graph = arrange({ nodes })
  for (const n of graph.nodes) {
    n.selected = n.id === focus?.id
    n.data.status = state?.[n.id]?.status ?? 'PENDING'
  }
  return (
    <div style={{ height: 320, minWidth: 0 }}>
      <ReactFlow
        {...graph}
        nodeTypes={nodeTypes}
        nodesDraggable={false}
        nodesConnectable={false}
        onNodeClick={(_, node) => locate(node.id)}
        elementsSelectable={false}
        fitView
        fitViewOptions={{ minZoom: 0.1, padding: 0.2 }}
        minZoom={0.1}
        maxZoom={1.5}
        colorMode="dark"
        panOnScroll={false}
        zoomOnScroll={false}
      >
        <ZoomToNode focus={focus} />
        <Background />
        <Controls showInteractive={false} />
      </ReactFlow>
    </div>
  )
}
