import adminAccessKeys from './adminAccessKeys'
import modelIdentification from './modelIdentification'
import modelBenchmark from './modelBenchmark'
import mcp from './mcp'
import home from './home'
import dashboard from './dashboard'
import channelMonitorV2 from './channelMonitorV2'
import batchImage from './batchImage'
import admin from './admin'
import publicTransit from './publicTransit'
import drawing from './drawing'

export default {
  ...home,
  drawing,
  modelBenchmark,
  modelIdentification,
  adminAccessKeys,
  mcp,
  ...dashboard,
  ...channelMonitorV2,
  ...batchImage,
  admin,
  ...publicTransit,
}
