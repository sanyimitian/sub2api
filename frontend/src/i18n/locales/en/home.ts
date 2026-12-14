import common from './common'
import landing from './landing'
import misc from './misc'
import regionAccess from './regionAccess'
import support from './support'

// 首页和全局组件（公告、客服、地区提示、管理员合规弹窗）共用的文案。
export default { ...landing, ...common, ...misc, regionAccess, support }
