let pendingChanges = false
export const setPendingChanges = (value: boolean) => {
  pendingChanges = value
}
export const canLeave = () =>
  !pendingChanges || window.confirm('尚有未保存的修改，确定离开？')
