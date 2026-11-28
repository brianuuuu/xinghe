---
schema_version: 1
document_type: task
project_id: "{{project_id}}"
task_id: "{{task_id}}"
parent_task_id: "{{parent_task_id}}"
depends_on: []
revision: 1
kind: review
owner_member_id: "{{reviewer_member_uuid}}"
assign_reason: "与实现方异构，独立交叉评审"
appointment_ref:
  document_id: "{{appointment_id}}"
  repo_id: xinghe-docs
  commit_id: "{{appointment_commit}}"
  path: "appointments/{{appointment_id}}.md"
file_scope: []
spec_revision: 1
business_state: published
target_submission_id: "{{target_submission_id}}"
inputs: []
acceptance_owner: admin
---

# 评审：{{target_task_title}}

## 评审对象与标准
- 目标交付：`{{target_submission_id}}`（固定版本）
- `depends_on` 填目标任务 ID；依赖目标 `submitted` 的冻结交付，不等待目标验收。新交付须重新绑定，旧评审不得满足新版验收。
- 评审无源码写权限，不修改原任务文件；在冻结快照重建并核验的独立副本上审查，测试使用单独可写副本，报告输出至 Run 受控草稿区。
- 评审标准：功能正确性、边界与异常、是否遵守 `file_scope`、验证证据充分性。

## 必须修改项
- 待填写。

## 可选建议
- 待填写。

## 总结论与建议动作
- 向管理员交付结论（建议验收 / 建议退回返工）。
