package com.cognos

import android.content.Context
import com.cognos.data.api.CognosApi
import com.cognos.data.secure.TokenStore

/**
 * Hand-built app graph (no DI framework — see plan). Owns the single API
 * client and token store for the process lifetime.
 */
class AppGraph(context: Context) {
    val tokenStore: TokenStore = TokenStore(context)
    val api: CognosApi = CognosApi(tokenProvider = { tokenStore.get() })
}
